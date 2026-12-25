package server

import (
	"context"
	"encoding/json"
	"net/url"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"golang.org/x/net/websocket"
)

func TestWorkspaceHostInvitation(t *testing.T) {
	f := newFixture(t, bootstrap.Config{Demo: true, OpenStores: bootstrap.LocalStores, OpenMemory: bootstrap.LocalMemory, OpenBindings: bootstrap.LocalBindings})
	handler := f.http.Config.Handler.(*Server)
	session := create(t, f, "one")
	path := "/v1/sessions/" + session.ID + "/share"
	body(t, f.request(t, "POST", path, []byte("{}"), nil), 404)
	handler.config.Workspace = &relay.Config{}
	data, _ := json.Marshal(map[string]any{"title": "two", "target": f.app.Service.DefaultTarget})
	var second hub.Session
	if json.Unmarshal(body(t, f.request(t, "POST", "/v1/sessions", data, nil), 201), &second) != nil || second.ID == "" {
		t.Fatal("missing explicit route")
	}
	body(t, f.request(t, "POST", "/v1/sessions", []byte(`{"target":{"engine_id":"invented"}}`), nil), 400)
	var share struct {
		Link  string
		Write bool
	}
	if json.Unmarshal(body(t, f.request(t, "POST", path, []byte("{}"), nil), 201), &share) != nil || share.Write {
		t.Fatal("read-only default")
	}
	u, e := url.Parse(share.Link)
	if e != nil || u.Host == "" || u.Fragment == "" {
		t.Fatal("no invitation")
	}
	ws, e := websocket.Dial("ws://"+u.Host+"/viewer", "", "http://"+u.Host)
	if e != nil {
		t.Fatal(e)
	}
	defer ws.Close()
	_ = ws.SetDeadline(time.Now().Add(4 * time.Second))
	if e = websocket.JSON.Send(ws, map[string]string{"type": "join", "token": u.Fragment}); e != nil {
		t.Fatal(e)
	}
	var joined struct{ Type string }
	if e = websocket.JSON.Receive(ws, &joined); e != nil || joined.Type != "connected" {
		t.Fatal(joined, e)
	}
	hello, err := syncwire.EncodeAction(syncwire.Action{Type: "attach", Client: [16]byte{1}})
	if err != nil || websocket.Message.Send(ws, hello) != nil {
		t.Fatal("attach")
	}
	for _, want := range []string{"ready", "attached", "checkpoint", "state"} {
		var b []byte
		if e = websocket.Message.Receive(ws, &b); e != nil {
			t.Fatal(e)
		}
		m, e := syncwire.DecodeGUI(b)
		if e != nil || m.Type != want || m.Write || want == "ready" && m.Title != "one" {
			t.Fatal("bad scope", m, e)
		}
	}
	body(t, f.request(t, "POST", path, []byte("{}"), nil), 409)
	body(t, f.request(t, "DELETE", "/v1/sessions/"+second.ID+"/share", nil, nil), 404)
	body(t, f.request(t, "DELETE", path, nil, nil), 204)
	var v []byte
	if websocket.Message.Receive(ws, &v) == nil {
		t.Fatal("viewer survived revoke")
	}
}

func TestWorkspaceShareUsesNarrowCommandsAndAbortsOnClose(t *testing.T) {
	f := newFixture(t, bootstrap.Config{Demo: true, OpenStores: bootstrap.LocalStores, OpenMemory: bootstrap.LocalMemory, OpenBindings: bootstrap.LocalBindings})
	handler := f.http.Config.Handler.(*Server)
	handler.config.Workspace = &relay.Config{}
	handler.config.Commands = f.app.RemoteCommands()
	session := create(t, f, "narrow")
	path := "/v1/sessions/" + session.ID + "/share"

	var share struct {
		Link  string
		Write bool
	}
	if json.Unmarshal(body(t, f.request(t, "POST", path, []byte(`{"write":true}`), nil), 201), &share) != nil || !share.Write || share.Link == "" {
		t.Fatalf("write share with narrow Commands failed: %+v", share)
	}
	if err := handler.Close(); err != nil {
		t.Fatal(err)
	}
	if got := handler.invitation.slot.Current(); got != (guishare.Invitation{}) {
		t.Fatalf("invitation survived Server.Close: %+v", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := handler.invitation.slot.Open(ctx, context.Background(), handler.done, session.ID, false, time.Second, func(context.Context, func(string) error) error {
		return nil
	}); err != guishare.ErrInvitationAborted {
		t.Fatalf("Open after Close = %v, want ErrInvitationAborted", err)
	}
}
