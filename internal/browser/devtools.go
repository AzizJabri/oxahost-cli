package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/coder/websocket"
)

// devTools is a minimal Chrome DevTools Protocol client.
type devTools struct {
	ws *websocket.Conn
	id int
}

type params map[string]any

func dial(ctx context.Context, wsURL string) (*devTools, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	// No proxy: this connection must stay on this computer.
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{}}})
	if err != nil {
		return nil, fmt.Errorf("Could not connect to the browser: %w", err)
	}
	ws.SetReadLimit(64 << 20)
	return &devTools{ws: ws}, nil
}

// call runs a command, in the given tab session if any, and decodes its result
// into out unless that is nil. It does not stop on Ctrl+C, which would break the
// connection before the window can be closed; its timeout is short instead.
func (d *devTools) call(sessionID, method string, p params, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	d.id++
	msg := map[string]any{"id": d.id, "method": method}
	if p != nil {
		msg["params"] = p
	}
	if sessionID != "" {
		msg["sessionId"] = sessionID
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := d.ws.Write(ctx, websocket.MessageText, data); err != nil {
		return errLost
	}
	for {
		_, data, err := d.ws.Read(ctx)
		if err != nil {
			return errLost
		}
		var reply struct {
			ID     int
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if err := json.Unmarshal(data, &reply); err != nil {
			return errLost
		}
		if reply.ID != d.id {
			continue // an event
		}
		if reply.Error != nil {
			return fmt.Errorf("DevTools error: %s", reply.Error.Message)
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(reply.Result, out)
	}
}

func (d *devTools) close() { d.ws.CloseNow() }

var errLost = errors.New("Lost the connection to the browser window (was it closed before the login finished?)")
