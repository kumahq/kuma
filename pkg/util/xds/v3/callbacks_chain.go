package v3

import (
	"context"
	"slices"

	envoy_core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_sd "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	envoy_xds "github.com/envoyproxy/go-control-plane/pkg/server/v3"
)

type CallbacksChain []envoy_xds.Callbacks

var _ envoy_xds.Callbacks = CallbacksChain{}

// OnStreamOpen is called once an xDS stream is open with a stream ID and the type URL (or "" for ADS).
// Returning an error will end processing and close the stream. OnStreamClosed will still be called.
func (chain CallbacksChain) OnStreamOpen(ctx context.Context, streamID int64, typ string) error {
	for _, cb := range chain {
		if err := cb.OnStreamOpen(ctx, streamID, typ); err != nil {
			return err
		}
	}
	return nil
}

// OnStreamClosed is called immediately prior to closing an xDS stream with a stream ID.
func (chain CallbacksChain) OnStreamClosed(ctx context.Context, streamID int64, node *envoy_core.Node) {
	for _, cb := range slices.Backward(chain) {
		cb.OnStreamClosed(ctx, streamID, node)
	}
}

// OnStreamRequest is called once a request is received on a stream.
// Returning an error will end processing and close the stream. OnStreamClosed will still be called.
func (chain CallbacksChain) OnStreamRequest(ctx context.Context, streamID int64, req *envoy_sd.DiscoveryRequest) error {
	for _, cb := range chain {
		if err := cb.OnStreamRequest(ctx, streamID, req); err != nil {
			return err
		}
	}
	return nil
}

// OnStreamResponse is called immediately prior to sending a response on a stream.
func (chain CallbacksChain) OnStreamResponse(ctx context.Context, streamID int64, req *envoy_sd.DiscoveryRequest, resp *envoy_sd.DiscoveryResponse) {
	for _, cb := range slices.Backward(chain) {
		cb.OnStreamResponse(ctx, streamID, req, resp)
	}
}

// OnFetchRequest is called for each Fetch request. Returning an error will end processing of the
// request and respond with an error.
func (chain CallbacksChain) OnFetchRequest(ctx context.Context, req *envoy_sd.DiscoveryRequest) error {
	for _, cb := range chain {
		if err := cb.OnFetchRequest(ctx, req); err != nil {
			return err
		}
	}
	return nil
}

// OnFetchRequest is called for each Fetch request. Returning an error will end processing of the
// request and respond with an error.
// OnFetchResponse is called immediately prior to sending a response.
func (chain CallbacksChain) OnFetchResponse(req *envoy_sd.DiscoveryRequest, resp *envoy_sd.DiscoveryResponse) {
	for _, cb := range slices.Backward(chain) {
		cb.OnFetchResponse(req, resp)
	}
}

func (chain CallbacksChain) OnDeltaStreamOpen(ctx context.Context, streamID int64, typeURL string) error {
	for _, cb := range chain {
		if err := cb.OnDeltaStreamOpen(ctx, streamID, typeURL); err != nil {
			return err
		}
	}

	return nil
}

func (chain CallbacksChain) OnDeltaStreamClosed(ctx context.Context, streamID int64, node *envoy_core.Node) {
	for _, cb := range slices.Backward(chain) {
		cb.OnDeltaStreamClosed(ctx, streamID, node)
	}
}

func (chain CallbacksChain) OnStreamDeltaRequest(ctx context.Context, streamID int64, request *envoy_sd.DeltaDiscoveryRequest) error {
	for _, cb := range chain {
		if err := cb.OnStreamDeltaRequest(ctx, streamID, request); err != nil {
			return err
		}
	}

	return nil
}

func (chain CallbacksChain) OnStreamDeltaResponse(ctx context.Context, streamID int64, request *envoy_sd.DeltaDiscoveryRequest, response *envoy_sd.DeltaDiscoveryResponse) {
	for _, cb := range slices.Backward(chain) {
		cb.OnStreamDeltaResponse(ctx, streamID, request, response)
	}
}
