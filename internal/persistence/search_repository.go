package persistence

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SearchQuery is the PostgreSQL search contract shared by HTTP search and
// future projection-backed search callers.
type SearchQuery struct {
	Query  string
	Sort   int32
	Order  int32
	Cursor string
	Limit  int
}

// SearchRow is the storage representation of one public gig search result.
type SearchRow struct {
	ID             string
	Title          string
	Description    string
	Picture        string
	ReviewsCount   int64
	Rating         float64
	MinPrice       int64
	Slug           string
	FreelancerID   string
	SellerUsername string
	PublishedAt    time.Time
	SearchScore    float64
	SortPrice      int64
}

type searchCursor struct {
	Score     float64 `json:"score,omitempty"`
	SortValue string  `json:"sort_value"`
	GigID     string  `json:"gig_id"`
}

// SearchGigs executes the PostgreSQL search query used by the monolith v2
// search endpoint. Ranking and sort choices mirror the search microservice
// contract while storage remains owned by PostgreSQL.
func (s *Store) SearchGigs(ctx context.Context, q SearchQuery) ([]SearchRow, error) {
	q.Query = strings.TrimSpace(q.Query)
	if q.Limit <= 0 {
		q.Limit = 20
	}
	where := []string{"g.status='published'"}
	args := []any{}
	argPos := 1
	if q.Query != "" {
		where = append(where, fmt.Sprintf("(similarity(COALESCE(g.title, ''), $%d) >= 0.2 OR similarity(COALESCE(g.description, ''), $%d) >= 0.2 OR g.title ILIKE $%d OR COALESCE(g.description, '') ILIKE $%d)", argPos, argPos, argPos+1, argPos+2))
		args = append(args, q.Query, "%"+q.Query+"%", "%"+q.Query+"%")
		argPos += 3
	}
	direction := "DESC"
	if q.Order == 1 {
		direction = "ASC"
	}
	primary := "COALESCE(g.published_at, g.created_at) " + direction
	if q.Sort == 1 {
		primary = "COALESCE(mp.min_price_cents, 0) " + direction
	}
	order := primary + ", g.gig_id DESC"
	scoreExpr := "0::double precision"
	if q.Query != "" {
		scoreExpr = "(similarity(COALESCE(g.title, ''), $1) * 3 + similarity(COALESCE(g.description, ''), $1))"
		// The service search contract sorts by its multi_match score. Keep the
		// PostgreSQL replacement on the same title^3 weighted score used in scoreExpr.
		order = scoreExpr + " DESC, " + order
	}
	if q.Cursor != "" {
		cursor, err := decodeSearchCursor(q.Cursor)
		if err != nil {
			return nil, fmt.Errorf("invalid search cursor: %w", err)
		}
		primaryExpr := "COALESCE(g.published_at, g.created_at)"
		if q.Sort == 1 {
			primaryExpr = "COALESCE(mp.min_price_cents, 0)"
		}
		primaryArg := argPos
		idArg := argPos + 1
		scoreArg := 0
		if q.Query != "" {
			scoreArg = argPos
			primaryArg = argPos + 1
			idArg = argPos + 2
			args = append(args, cursor.Score)
		}
		if q.Sort == 1 {
			price, err := strconv.ParseInt(cursor.SortValue, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid search cursor price: %w", err)
			}
			args = append(args, price, cursor.GigID)
		} else {
			published, err := time.Parse(time.RFC3339Nano, cursor.SortValue)
			if err != nil {
				return nil, fmt.Errorf("invalid search cursor timestamp: %w", err)
			}
			args = append(args, published, cursor.GigID)
		}
		comparison := "<"
		if q.Order == 1 {
			comparison = ">"
		}
		keyset := fmt.Sprintf("((%s %s $%d) OR (%s = $%d AND g.gig_id < $%d))", primaryExpr, comparison, primaryArg, primaryExpr, primaryArg, idArg)
		if q.Query != "" {
			scoreExpr := "(similarity(COALESCE(g.title, ''), $1) * 3 + similarity(COALESCE(g.description, ''), $1))"
			keyset = fmt.Sprintf("(%s < $%d OR (%s = $%d AND %s))", scoreExpr, scoreArg, scoreExpr, scoreArg, keyset)
			argPos += 3
		} else {
			argPos += 2
		}
		where = append(where, keyset)
	}
	query := fmt.Sprintf(`
		WITH review_stats AS (
			SELECT gig_id, COUNT(*) AS total_reviews, COALESCE(AVG(rating), 0) AS rating_avg
			FROM reviews GROUP BY gig_id
		), min_prices AS (
			SELECT gig_id, COALESCE(MIN(price_cents), 0) AS min_price_cents
			FROM packages GROUP BY gig_id
		)
		SELECT g.gig_id, g.title, COALESCE(g.description, ''), COALESCE(g.picture_url, ''),
			COALESCE(rs.total_reviews, 0), COALESCE(rs.rating_avg, 0), COALESCE(mp.min_price_cents, 0),
			COALESCE(g.slug, ''), COALESCE(g.seller_user_id::text, ''), COALESCE(g.seller_username, ''),
			COALESCE(g.published_at, g.created_at),
			%s,
			COALESCE(mp.min_price_cents, 0)
		FROM services g
		LEFT JOIN review_stats rs ON rs.gig_id = g.gig_id
		LEFT JOIN min_prices mp ON mp.gig_id = g.gig_id
		WHERE %s ORDER BY %s LIMIT $%d
	`, scoreExpr, joinSearchWhere(where), order, argPos)
	args = append(args, q.Limit)
	rows, err := s.QueryxContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SearchRow, 0, q.Limit)
	for rows.Next() {
		var row SearchRow
		if err := rows.Scan(&row.ID, &row.Title, &row.Description, &row.Picture, &row.ReviewsCount, &row.Rating, &row.MinPrice, &row.Slug, &row.FreelancerID, &row.SellerUsername, &row.PublishedAt, &row.SearchScore, &row.SortPrice); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func EncodeSearchCursor(row SearchRow, sort int32, query string) string {
	value := row.PublishedAt.UTC().Format(time.RFC3339Nano)
	if sort == 1 {
		value = strconv.FormatInt(row.SortPrice, 10)
	}
	fields := []any{value, row.ID}
	if query != "" {
		fields = []any{row.SearchScore, value, row.ID}
	}
	payload, _ := json.Marshal(fields)
	return base64.StdEncoding.EncodeToString(payload)
}

// ValidateSearchCursor checks the opaque keyset token before an HTTP request
// reaches the database, preserving the API's bad-request contract.
func ValidateSearchCursor(token string) error {
	if token == "" {
		return nil
	}
	_, err := decodeSearchCursor(token)
	return err
}

func decodeSearchCursor(token string) (searchCursor, error) {
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return searchCursor{}, err
	}
	var fields []json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || (len(fields) != 2 && len(fields) != 3) {
		return searchCursor{}, fmt.Errorf("malformed cursor")
	}
	cursor := searchCursor{}
	if len(fields) == 3 {
		if err := json.Unmarshal(fields[0], &cursor.Score); err != nil {
			return searchCursor{}, fmt.Errorf("malformed cursor score")
		}
		fields = fields[1:]
	}
	if err := json.Unmarshal(fields[0], &cursor.SortValue); err != nil {
		return searchCursor{}, fmt.Errorf("malformed cursor sort value")
	}
	if err := json.Unmarshal(fields[1], &cursor.GigID); err != nil || cursor.GigID == "" || cursor.SortValue == "" {
		return searchCursor{}, fmt.Errorf("malformed cursor")
	}
	return cursor, nil
}

func joinSearchWhere(parts []string) string {
	result := parts[0]
	for _, part := range parts[1:] {
		result += " AND " + part
	}
	return result
}
