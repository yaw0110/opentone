package download

import (
	"net/http"

	"github.com/yaw0110/opentone/sidecar/internal/sse"
)

// Event, Hub and ServeSSE live in internal/sse so the agent channel can use the same
// broadcast. These names stay so existing download call sites do not change.
type (
	Event      = sse.Event
	Hub        = sse.Hub
	Subscriber = sse.Subscriber
)

func NewHub() *Hub { return sse.NewHub() }

func ServeSSE(w http.ResponseWriter, r *http.Request, h *Hub, snapshot func() any) {
	sse.ServeSSE(w, r, h, snapshot)
}
