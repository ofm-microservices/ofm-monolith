package enum

type WebsocketRequestType int

const (
	ChatMessage = iota
	// BackendEvent carries server-side order and notification events over the shared websocket channel.
	BackendEvent
)
