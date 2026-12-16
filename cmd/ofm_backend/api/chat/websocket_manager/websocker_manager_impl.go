package websocketmanager

import (
	"context"
	"sync"

	"github.com/gofiber/contrib/websocket"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type connectionState struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

type webSocketManager struct {
	mu          sync.RWMutex
	connections map[string]*connectionState
}

func NewWebSocketManager() WebSocketManager {
	return &webSocketManager{
		connections: make(map[string]*connectionState),
	}
}

func (w *webSocketManager) AddConnection(id string, conn *websocket.Conn) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.connections[id] = &connectionState{conn: conn}
}

func (w *webSocketManager) GetConnection(id string) *websocket.Conn {
	w.mu.RLock()
	defer w.mu.RUnlock()
	state := w.connections[id]
	if state == nil {
		return nil
	}
	return state.conn
}

func (w *webSocketManager) RemoveConnection(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.connections, id)
}

func (w *webSocketManager) SendJSON(id string, payload any) error {
	return w.SendJSONContext(context.Background(), id, payload)
}

// SendJSONContext sends one frame while preserving the originating request
// trace across the synchronous WebSocket write.
func (w *webSocketManager) SendJSONContext(ctx context.Context, id string, payload any) error {
	w.mu.RLock()
	state := w.connections[id]
	w.mu.RUnlock()
	if state == nil || state.conn == nil {
		return nil
	}
	_, span := otel.Tracer("ofm-monolith").Start(ctx, "websocket.send", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("messaging.system", "websocket"),
	))
	defer span.End()
	state.mu.Lock()
	defer state.mu.Unlock()
	err := state.conn.WriteJSON(payload)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "websocket write failed")
	}
	return err
}
