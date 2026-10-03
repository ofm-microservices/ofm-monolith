-- Clean-bootstrap base for the legacy-compatible projection tables. Existing
-- deployments keep their schema; IF NOT EXISTS makes this migration additive.
CREATE TABLE IF NOT EXISTS categories (
    category_id bigint NOT NULL PRIMARY KEY, name text NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS users (
    user_id uuid NOT NULL, client_id uuid, email text NOT NULL DEFAULT '', username text NOT NULL DEFAULT '',
    first_name text NOT NULL DEFAULT '', surname text NOT NULL DEFAULT '', password_hash text NOT NULL DEFAULT '',
    role text NOT NULL DEFAULT 'user', avatar_url text NOT NULL DEFAULT '', about text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS services (
    gig_id uuid NOT NULL, seller_user_id uuid NOT NULL, seller_username text NOT NULL DEFAULT '', slug text NOT NULL DEFAULT '', title text NOT NULL DEFAULT '',
    short_info text NOT NULL DEFAULT '', description text NOT NULL DEFAULT '', category_id bigint, currency text NOT NULL DEFAULT 'USD',
    status text NOT NULL DEFAULT 'draft', picture_file_id uuid, picture_url text NOT NULL DEFAULT '', published_at timestamptz, basic_info_completed boolean NOT NULL DEFAULT false,
    packages_completed boolean NOT NULL DEFAULT false, requirements_completed boolean NOT NULL DEFAULT false,
    media_completed boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS packages (
    package_id uuid NOT NULL, gig_id uuid NOT NULL, tier text NOT NULL DEFAULT '', description text NOT NULL DEFAULT '',
    delivery_days integer NOT NULL DEFAULT 0, price_cents integer NOT NULL DEFAULT 0, sort_order integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS service_questions (
    question_id uuid NOT NULL, gig_id uuid NOT NULL, content text NOT NULL DEFAULT '', sort_order integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS services_files (
    media_id uuid NOT NULL, gig_id uuid NOT NULL, file_id uuid, url text NOT NULL DEFAULT '', sort_order integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS signup_sessions (
    session_id uuid NOT NULL, client_id uuid NOT NULL, user_id uuid, email text NOT NULL, username text NOT NULL,
    first_name text NOT NULL DEFAULT '', surname text NOT NULL DEFAULT '', password_hash text NOT NULL, verification_code text NOT NULL,
    status text NOT NULL DEFAULT 'pending', verified_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS auth_refresh_tokens (
    token_id uuid NOT NULL, user_id uuid NOT NULL, refresh_token text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS orders (
    order_id uuid NOT NULL, saga_id uuid, buyer_id uuid NOT NULL, seller_user_id uuid NOT NULL, gig_id uuid,
    package_id uuid, status text NOT NULL DEFAULT 'requirements_pending', idempotency_key text NOT NULL DEFAULT '',
    payment_intent_id uuid, payment_release_id uuid, failure_reason text, revision_count_used integer NOT NULL DEFAULT 0,
    disputed_at timestamptz, delivered_at timestamptz, completed_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS reviews (
    review_id uuid NOT NULL, order_id uuid NOT NULL, gig_id uuid NOT NULL, buyer_id uuid NOT NULL, seller_user_id uuid NOT NULL,
    rating integer NOT NULL, content text NOT NULL DEFAULT '', seller_username text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
