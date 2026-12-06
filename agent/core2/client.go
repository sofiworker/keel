package core2

import (
	"context"
	"sync"
)

type Client interface {
	Generate(context.Context, Request) (Response, error)
}

type ClientFunc func(context.Context, Request) (Response, error)

func (f ClientFunc) Generate(ctx context.Context, request Request) (Response, error) {
	return f(ctx, request)
}

type StreamClient interface {
	Stream(context.Context, Request) (Stream, error)
}

type Stream interface {
	Next(context.Context) (Delta, error)
	Close() error
}

// A stream ends with one complete Response. Partial arguments are never executed.
type Delta struct {
	TurnID      string
	ModelCallID string
	Offset      int64
	Content     string
	Response    *Response
}

// ClientHook intercepts outbound model requests and inbound responses on a Client.
type ClientHook interface {
	BeforeRequest(ctx context.Context, req *Request) (context.Context, error)
	AfterResponse(ctx context.Context, req Request, resp *Response, err error) error
}

// ClientHooks adapts optional Before/After functions to ClientHook.
type ClientHooks struct {
	Before func(ctx context.Context, req *Request) (context.Context, error)
	After  func(ctx context.Context, req Request, resp *Response, err error) error
}

func (h ClientHooks) BeforeRequest(ctx context.Context, req *Request) (context.Context, error) {
	if h.Before == nil {
		return ctx, nil
	}
	return h.Before(ctx, req)
}

func (h ClientHooks) AfterResponse(ctx context.Context, req Request, resp *Response, err error) error {
	if h.After == nil {
		return nil
	}
	return h.After(ctx, req, resp, err)
}

// NewArtifactResolveHook returns a ClientHook that restores offloaded Part.Ref
// payloads from store before sending the Request to the underlying Client.
func NewArtifactResolveHook(store ArtifactStore) ClientHook {
	return ClientHooks{
		Before: func(ctx context.Context, req *Request) (context.Context, error) {
			if store == nil || req == nil {
				return ctx, nil
			}
			for i := range req.Messages {
				for j := range req.Messages[i].Parts {
					resolved, err := ResolvePart(ctx, req.Messages[i].Parts[j], store)
					if err != nil {
						return ctx, err
					}
					req.Messages[i].Parts[j] = resolved
				}
			}
			return ctx, nil
		},
	}
}

// WrapClient decorates base with hooks while preserving optional StreamClient and
// ContextCompactingClient capabilities implemented by base.
func WrapClient(base Client, hooks ...ClientHook) Client {
	if base == nil {
		return nil
	}
	filtered := make([]ClientHook, 0, len(hooks))
	for _, h := range hooks {
		if h != nil {
			filtered = append(filtered, h)
		}
	}
	if len(filtered) == 0 {
		return base
	}
	core := &hookedClient{base: base, hooks: filtered}
	streamBase, isStream := base.(StreamClient)
	compactBase, isCompact := base.(ContextCompactingClient)
	switch {
	case isStream && isCompact:
		return &hookedFullClient{hookedClient: core, stream: streamBase, compact: compactBase}
	case isStream:
		return &hookedStreamClient{hookedClient: core, stream: streamBase}
	case isCompact:
		return &hookedCompactClient{hookedClient: core, compact: compactBase}
	default:
		return core
	}
}

type hookedClient struct {
	base  Client
	hooks []ClientHook
}

func (c *hookedClient) runBefore(ctx context.Context, req *Request) (context.Context, error) {
	for _, h := range c.hooks {
		nextCtx, err := h.BeforeRequest(ctx, req)
		if err != nil {
			return ctx, err
		}
		if nextCtx != nil {
			ctx = nextCtx
		}
	}
	return ctx, nil
}

func (c *hookedClient) runAfter(ctx context.Context, req Request, resp *Response, err error) error {
	for i := len(c.hooks) - 1; i >= 0; i-- {
		if afterErr := c.hooks[i].AfterResponse(ctx, req, resp, err); afterErr != nil && err == nil {
			err = afterErr
		}
	}
	return err
}

func (c *hookedClient) Generate(ctx context.Context, req Request) (Response, error) {
	reqCopy := clone(req)
	hookCtx, err := c.runBefore(ctx, &reqCopy)
	if err != nil {
		return Response{}, err
	}
	resp, err := c.base.Generate(hookCtx, reqCopy)
	if afterErr := c.runAfter(hookCtx, reqCopy, &resp, err); afterErr != nil {
		return resp, afterErr
	}
	return resp, nil
}

type hookedStreamClient struct {
	*hookedClient
	stream StreamClient
}

func (c *hookedStreamClient) Stream(ctx context.Context, req Request) (Stream, error) {
	reqCopy := clone(req)
	hookCtx, err := c.runBefore(ctx, &reqCopy)
	if err != nil {
		return nil, err
	}
	s, err := c.stream.Stream(hookCtx, reqCopy)
	if err != nil {
		return nil, c.runAfter(hookCtx, reqCopy, nil, err)
	}
	return &hookedStream{inner: s, ctx: hookCtx, req: reqCopy, client: c.hookedClient}, nil
}

type hookedCompactClient struct {
	*hookedClient
	compact ContextCompactingClient
}

func (c *hookedCompactClient) CompactContext(ctx context.Context, req Request) (NativeCompaction, error) {
	reqCopy := clone(req)
	hookCtx, err := c.runBefore(ctx, &reqCopy)
	if err != nil {
		return NativeCompaction{}, err
	}
	native, err := c.compact.CompactContext(hookCtx, reqCopy)
	if afterErr := c.runAfter(hookCtx, reqCopy, nil, err); afterErr != nil {
		return native, afterErr
	}
	return native, nil
}

type hookedFullClient struct {
	*hookedClient
	stream  StreamClient
	compact ContextCompactingClient
}

func (c *hookedFullClient) Stream(ctx context.Context, req Request) (Stream, error) {
	return (&hookedStreamClient{hookedClient: c.hookedClient, stream: c.stream}).Stream(ctx, req)
}

func (c *hookedFullClient) CompactContext(ctx context.Context, req Request) (NativeCompaction, error) {
	return (&hookedCompactClient{hookedClient: c.hookedClient, compact: c.compact}).CompactContext(ctx, req)
}

type hookedStream struct {
	inner  Stream
	ctx    context.Context
	req    Request
	client *hookedClient
	once   sync.Once
}

func (s *hookedStream) Next(ctx context.Context) (Delta, error) {
	delta, err := s.inner.Next(ctx)
	if err != nil {
		s.once.Do(func() {
			err = s.client.runAfter(s.ctx, s.req, nil, err)
		})
		return Delta{}, err
	}
	if delta.Response != nil {
		s.once.Do(func() {
			if afterErr := s.client.runAfter(s.ctx, s.req, delta.Response, nil); afterErr != nil {
				err = afterErr
			}
		})
		if err != nil {
			return Delta{}, err
		}
	}
	return delta, nil
}

func (s *hookedStream) Close() error {
	return s.inner.Close()
}
