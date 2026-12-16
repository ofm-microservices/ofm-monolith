package websocketmanager

import (
	"context"

	"github.com/gofiber/contrib/websocket"
)

type WebSocketManager interface {
	AddConnection(id string, conn *websocket.Conn)
	RemoveConnection(id string)
	GetConnection(id string) *websocket.Conn
	SendJSON(id string, payload any) error
	SendJSONContext(ctx context.Context, id string, payload any) error
}
