package collab_test

import (
	"encoding/json"
	"testing"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collab"
)

func TestDecodeInboundAcceptsValidSubscribe(t *testing.T) {
	msg, err := collab.DecodeInbound([]byte(`{"v":1,"type":"subscribe","project_id":"p-1"}`))
	if err != nil {
		t.Fatalf("expected valid message, got error: %v", err)
	}
	if msg.Type != collab.TypeSubscribe {
		t.Fatalf("expected type %q, got %q", collab.TypeSubscribe, msg.Type)
	}
	if msg.ProjectID != "p-1" {
		t.Fatalf("expected project_id p-1, got %q", msg.ProjectID)
	}
}

func TestDecodeInboundAcceptsDocSubscribe(t *testing.T) {
	msg, err := collab.DecodeInbound([]byte(`{"v":1,"type":"doc.subscribe","task_id":"t-1","after_seq":7}`))
	if err != nil {
		t.Fatalf("expected valid message, got error: %v", err)
	}
	if msg.Type != collab.TypeDocSubscribe {
		t.Fatalf("expected type %q, got %q", collab.TypeDocSubscribe, msg.Type)
	}
	if msg.TaskID != "t-1" {
		t.Fatalf("expected task_id t-1, got %q", msg.TaskID)
	}
	if msg.AfterSeq != 7 {
		t.Fatalf("expected after_seq 7, got %d", msg.AfterSeq)
	}
}

func TestDecodeInboundAcceptsDocUpdate(t *testing.T) {
	msg, err := collab.DecodeInbound([]byte(`{"v":1,"type":"doc.update","task_id":"t-1","client_msg_id":"c-9","update":"AQID","snapshot":"BAUG","snapshot_kind":"yjs","text":"hello"}`))
	if err != nil {
		t.Fatalf("expected valid message, got error: %v", err)
	}
	if msg.Type != collab.TypeDocUpdate {
		t.Fatalf("expected type %q, got %q", collab.TypeDocUpdate, msg.Type)
	}
	if msg.ClientMsgID != "c-9" {
		t.Fatalf("expected client_msg_id c-9, got %q", msg.ClientMsgID)
	}
	if string(msg.Update) != "\x01\x02\x03" {
		t.Fatalf("expected base64-decoded update bytes, got %v", msg.Update)
	}
	if string(msg.Snapshot) != "\x04\x05\x06" || msg.SnapshotKind != "yjs" {
		t.Fatalf("expected yjs snapshot bytes, got kind %q payload %v", msg.SnapshotKind, msg.Snapshot)
	}
	if msg.Text != "hello" {
		t.Fatalf("expected text projection, got %q", msg.Text)
	}
}

func TestDecodeInboundAcceptsDocPresence(t *testing.T) {
	msg, err := collab.DecodeInbound([]byte(`{"v":1,"type":"doc.presence","task_id":"t-1","presence":{"cursor":7,"typing":true}}`))
	if err != nil {
		t.Fatalf("expected valid presence message, got error: %v", err)
	}
	if msg.Type != collab.TypeDocPresence {
		t.Fatalf("expected type %q, got %q", collab.TypeDocPresence, msg.Type)
	}
	if msg.TaskID != "t-1" {
		t.Fatalf("expected task_id t-1, got %q", msg.TaskID)
	}
	var p struct {
		Cursor int  `json:"cursor"`
		Typing bool `json:"typing"`
	}
	if err := json.Unmarshal(msg.Presence, &p); err != nil {
		t.Fatalf("presence payload is not opaque-passthrough JSON: %v", err)
	}
	if p.Cursor != 7 || !p.Typing {
		t.Fatalf("presence payload = %+v, want {7 true}", p)
	}
}

func TestDecodeInboundRejectsDocPresenceMissingTask(t *testing.T) {
	_, err := collab.DecodeInbound([]byte(`{"v":1,"type":"doc.presence","presence":{}}`))
	var protoErr *collab.ProtocolError
	if !asProtocolError(err, &protoErr) || protoErr.Code != collab.CodeInvalidMessage {
		t.Fatalf("expected invalid_message protocol error, got %v", err)
	}
}

func TestDecodeInboundRejectsDocUpdateMissingTask(t *testing.T) {
	_, err := collab.DecodeInbound([]byte(`{"v":1,"type":"doc.update","update":"AQID","text":"x"}`))
	var protoErr *collab.ProtocolError
	if !asProtocolError(err, &protoErr) || protoErr.Code != collab.CodeInvalidMessage {
		t.Fatalf("expected invalid_message protocol error, got %v", err)
	}
}

func TestDecodeInboundRejectsMalformedDocUpdate(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "missing client message id", raw: `{"v":1,"type":"doc.update","task_id":"t-1","update":"AQID","snapshot":"BAUG","snapshot_kind":"yjs","text":"x"}`},
		{name: "missing update", raw: `{"v":1,"type":"doc.update","task_id":"t-1","client_msg_id":"c-1","snapshot":"BAUG","snapshot_kind":"yjs","text":"x"}`},
		{name: "missing snapshot", raw: `{"v":1,"type":"doc.update","task_id":"t-1","client_msg_id":"c-1","update":"AQID","snapshot_kind":"yjs","text":"x"}`},
		{name: "invalid snapshot kind", raw: `{"v":1,"type":"doc.update","task_id":"t-1","client_msg_id":"c-1","update":"AQID","snapshot":"BAUG","snapshot_kind":"text","text":"x"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := collab.DecodeInbound([]byte(tt.raw))
			var protoErr *collab.ProtocolError
			if !asProtocolError(err, &protoErr) || protoErr.Code != collab.CodeInvalidMessage {
				t.Fatalf("expected invalid_message protocol error, got %v", err)
			}
		})
	}
}

func TestDecodeInboundRejectsMalformedJSON(t *testing.T) {
	_, err := collab.DecodeInbound([]byte(`{not json`))
	var protoErr *collab.ProtocolError
	if !asProtocolError(err, &protoErr) {
		t.Fatalf("expected *collab.ProtocolError, got %T (%v)", err, err)
	}
	if protoErr.Code != collab.CodeInvalidMessage {
		t.Fatalf("expected code %q, got %q", collab.CodeInvalidMessage, protoErr.Code)
	}
}

func TestDecodeInboundRejectsUnsupportedVersion(t *testing.T) {
	_, err := collab.DecodeInbound([]byte(`{"v":99,"type":"subscribe","project_id":"p-1"}`))
	var protoErr *collab.ProtocolError
	if !asProtocolError(err, &protoErr) || protoErr.Code != collab.CodeInvalidMessage {
		t.Fatalf("expected invalid_message protocol error, got %v", err)
	}
}

func TestErrorOutboundCarriesCodeAndMessage(t *testing.T) {
	raw, err := json.Marshal(collab.ErrorOutbound(collab.CodeForbidden, "no access to project"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded["v"].(float64) != float64(collab.ProtocolVersion) {
		t.Fatalf("expected protocol version %d, got %v", collab.ProtocolVersion, decoded["v"])
	}
	if decoded["type"] != "error" || decoded["code"] != "forbidden" {
		t.Fatalf("unexpected error envelope: %v", decoded)
	}
}

func asProtocolError(err error, target **collab.ProtocolError) bool {
	pe, ok := err.(*collab.ProtocolError)
	if ok {
		*target = pe
	}
	return ok
}
