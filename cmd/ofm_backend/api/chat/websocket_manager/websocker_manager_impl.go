package websocketmanager

import (
	"sync"

	"github.com/gofiber/contrib/websocket"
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
	w.mu.RLock()
	state := w.connections[id]
	w.mu.RUnlock()
	if state == nil || state.conn == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.conn.WriteJSON(payload)
}
