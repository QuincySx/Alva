package relay

import (
	"golang.org/x/net/websocket"
	"time"
)

type wireFrame struct {
	data   []byte
	binary bool
}

var applicationFrame = websocket.Codec{Unmarshal: func(data []byte, kind byte, out any) error {
	if kind != websocket.TextFrame && kind != websocket.BinaryFrame {
		return websocket.ErrNotSupported
	}
	*out.(*wireFrame) = wireFrame{data, kind == websocket.BinaryFrame}
	return nil
}}

func (f wireFrame) send(ws *websocket.Conn) error {
	if !f.binary {
		return sendText(ws, f.data)
	}
	if err := ws.SetWriteDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return err
	}
	if err := websocket.Message.Send(ws, f.data); err != nil {
		return err
	}
	return ws.SetWriteDeadline(time.Time{})
}
