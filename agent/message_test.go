package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestMessagePartsAndPlainText(t *testing.T) {
	plain := Message{Role: User, Content: "hello"}
	if plain.PlainText() != "hello" {
		t.Fatalf("unexpected plain text: %q", plain.PlainText())
	}

	multi := Message{
		Role: User,
		Parts: []Part{
			ThinkingPart("internal"),
			TextPart("first "),
			ImageURLPart("https://example.com/a.png", "image/png"),
			TextPart("second"),
		},
	}
	if multi.PlainText() != "first second" {
		t.Fatalf("unexpected PlainText: %q", multi.PlainText())
	}
	if !multi.hasMediaParts() {
		t.Fatal("expected media parts")
	}

	raw, err := json.Marshal(multi)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Message
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Parts) != 4 || decoded.Parts[2].URL != "https://example.com/a.png" {
		t.Fatalf("unexpected decoded parts: %+v", decoded.Parts)
	}
}

func TestMessagePartsOffloadAndMediaCapability(t *testing.T) {
	ctx := context.Background()

	t.Run("RejectsMediaWhenModelDoesNotSupportMedia", func(t *testing.T) {
		agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
			return final("ok"), nil
		}))
		err := agent.Run(ctx, MessagesSource(Message{
			Role:  User,
			Parts: []Part{TextPart("look"), ImageDataPart([]byte("png-bytes"), "image/png")},
		}), nil)
		if err != nil {
			t.Fatal(err)
		}
		cp, err := agent.Checkpoint(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if cp.Turns[0].Status != Failed || !strings.Contains(cp.Turns[0].Failure, ErrUnsupportedCapability.Error()) {
			t.Fatalf("expected unsupported capability failure, got %+v", cp.Turns[0])
		}
	})

	t.Run("RejectsInvalidPartInput", func(t *testing.T) {
		agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
			return final("ok"), nil
		}))
		err := agent.Run(ctx, MessagesSource(Message{
			Role:  User,
			Parts: []Part{{Kind: PartKind("unknown")}},
		}), nil)
		if !errors.Is(err, ErrInput) {
			t.Fatalf("expected ErrInput, got %v", err)
		}
	})

	t.Run("OffloadsLargePartDataAndText", func(t *testing.T) {
		artifacts := NewMemoryArtifactStore()
		var seen Request
		binding := Binding{
			Model: Model{ID: "vision", Revision: "1", SupportsTools: true, SupportsMedia: true},
			Client: ClientFunc(func(_ context.Context, req Request) (Response, error) {
				seen = req
				return Response{
					FinishReason: FinishStop,
					Message: Message{
						Role:  Assistant,
						Parts: []Part{ThinkingPart("reasoning"), TextPart("answer")},
					},
				}, nil
			}),
			Counter: textCounter(),
		}
		agent, err := NewAgent(binding, WithPrompt(StaticPrompt("sys")), WithOffload(artifacts, 16), WithToolPolicy(ToolPolicy{Available: []string{"*"}, AlwaysLoaded: []string{"*"}, Default: Allow}))
		if err != nil {
			t.Fatal(err)
		}
		err = agent.Run(ctx, MessagesSource(Message{
			Role: User,
			Parts: []Part{
				TextPart(strings.Repeat("x", 32)),
				ImageDataPart([]byte(strings.Repeat("y", 32)), "image/png"),
			},
		}), nil)
		if err != nil {
			t.Fatal(err)
		}
		cp, cpErr := agent.Checkpoint(ctx)
		if cpErr != nil || cp.Turns[0].Status != Completed {
			t.Fatalf("expected completed turn, got cp=%+v err=%v", cp, cpErr)
		}
		if len(seen.Messages) != 1 || len(seen.Messages[0].Parts) != 2 {
			t.Fatalf("unexpected request messages: %+v", seen.Messages)
		}
		p0, p1 := seen.Messages[0].Parts[0], seen.Messages[0].Parts[1]
		if p0.Ref == nil || p0.Text != "" || p1.Ref == nil || len(p1.Data) != 0 {
			t.Fatalf("expected parts to be offloaded, got %+v", seen.Messages[0].Parts)
		}
		data, err := artifacts.Read(ctx, p1.Ref.ID, 0, 64)
		if err != nil || string(data) != strings.Repeat("y", 32) {
			t.Fatalf("unexpected offloaded image bytes: %q err=%v", string(data), err)
		}
	})
}

func TestDataURINormalizationAndClientHook(t *testing.T) {
	ctx := context.Background()
	artifacts := NewMemoryArtifactStore()
	rawImage := []byte("png-payload-longer-than-16-bytes")
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(rawImage)

	var seenPart Part
	var afterCalled bool

	baseClient := ClientFunc(func(_ context.Context, req Request) (Response, error) {
		seenPart = req.Messages[0].Parts[0]
		return final("ok"), nil
	})
	hooked := WrapClient(
		baseClient,
		NewArtifactResolveHook(artifacts),
		ClientHooks{
			After: func(_ context.Context, _ Request, resp *Response, err error) error {
				afterCalled = err == nil && resp != nil && resp.Message.Content == "ok"
				return nil
			},
		},
	)

	binding := Binding{
		Model:   Model{ID: "vision", Revision: "1", SupportsTools: true, SupportsMedia: true},
		Client:  hooked,
		Counter: textCounter(),
	}
	agent, err := NewAgent(binding, WithPrompt(StaticPrompt("sys")), WithOffload(artifacts, 16))
	if err != nil {
		t.Fatal(err)
	}
	err = agent.Run(ctx, MessagesSource(Message{
		Role:  User,
		Parts: []Part{ImageURLPart(dataURI, "")},
	}), nil)
	if err != nil {
		t.Fatal(err)
	}

	if string(seenPart.Data) != string(rawImage) || seenPart.MediaType != "image/png" || seenPart.URL != "" {
		t.Fatalf("expected resolved image bytes in client hook, got %+v", seenPart)
	}
	if seenPart.DataURI() != dataURI {
		t.Fatalf("unexpected DataURI roundtrip: %q", seenPart.DataURI())
	}
	if !afterCalled {
		t.Fatal("expected AfterResponse hook to run")
	}

	// Verify stored Checkpoint keeps offloaded state without raw image bytes.
	cp, err := agent.Checkpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	storedPart := cp.Context.Entries[0].Messages[0].Parts[0]
	if storedPart.Ref == nil || len(storedPart.Data) != 0 {
		t.Fatalf("expected checkpoint context to remain offloaded, got %+v", storedPart)
	}
}

type testHookStreamClient struct {
	seen []Part
}

func (c *testHookStreamClient) Generate(context.Context, Request) (Response, error) {
	return Response{}, ErrUnsupportedCapability
}

func (c *testHookStreamClient) Stream(_ context.Context, req Request) (Stream, error) {
	c.seen = append(c.seen, req.Messages[0].Parts...)
	return &testHookStream{}, nil
}

type testHookStream struct{ i int }

func (s *testHookStream) Next(context.Context) (Delta, error) {
	s.i++
	if s.i == 1 {
		resp := final("streamed")
		return Delta{Response: &resp}, nil
	}
	return Delta{}, io.EOF
}
func (*testHookStream) Close() error { return nil }

func TestWrapClientPreservesStreamClient(t *testing.T) {
	ctx := context.Background()
	artifacts := NewMemoryArtifactStore()
	id, err := artifacts.Put(ctx, []byte("offloaded-image"))
	if err != nil {
		t.Fatal(err)
	}
	base := &testHookStreamClient{}
	var afterResp string
	wrapped := WrapClient(
		base,
		NewArtifactResolveHook(artifacts),
		ClientHooks{
			After: func(_ context.Context, _ Request, resp *Response, err error) error {
				if err == nil && resp != nil {
					afterResp = resp.Message.Content
				}
				return nil
			},
		},
	)
	streamClient, ok := wrapped.(StreamClient)
	if !ok {
		t.Fatal("expected wrapped client to implement StreamClient")
	}
	stream, err := streamClient.Stream(ctx, Request{
		Messages: []Message{{
			Role: User,
			Parts: []Part{{
				Kind: PartImage,
				Ref:  &OffloadReference{ID: id, MediaType: "image/png", Size: int64(len("offloaded-image"))},
			}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	delta, err := stream.Next(ctx)
	if err != nil || delta.Response == nil || afterResp != "streamed" {
		t.Fatalf("unexpected stream result: delta=%+v err=%v after=%q", delta, err, afterResp)
	}
	if len(base.seen) != 1 || string(base.seen[0].Data) != "offloaded-image" {
		t.Fatalf("expected artifact resolved before Stream, got %+v", base.seen)
	}
}
