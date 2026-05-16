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
