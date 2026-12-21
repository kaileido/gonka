// Package grpcapi serves gonka.stream.v1.Stream/Subscribe from the broker.
package grpcapi

import (
	"context"
	"errors"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/status"

	"github.com/productscience/inference/stream/streamv1"

	"readd/broker"
)

// Service implements streamv1.StreamServer.
type Service struct {
	Broker *broker.Broker
}

var _ streamv1.StreamServer = (*Service)(nil)

// Subscribe streams the events the request selects; a request below the held history is OutOfRange and names the oldest held height, a negative from_height is InvalidArgument and a subscription over MaxSubscribers is ResourceExhausted.
func (service *Service) Subscribe(request *streamv1.SubscribeRequest, server streamv1.Stream_SubscribeServer) error {
	err := service.Broker.Subscribe(server.Context(), request, func(events []*streamv1.StreamEvent) error {
		for _, event := range events {
			if err := server.Send(event); err != nil {
				return err
			}
		}
		return nil
	})
	var notHeld *broker.NotHeldError
	switch {
	case errors.As(err, &notHeld):
		return status.Error(codes.OutOfRange, notHeld.Error())
	case errors.Is(err, broker.ErrSlowSubscriber), errors.Is(err, broker.ErrTooManySubscribers):
		return status.Error(codes.ResourceExhausted, err.Error())
	case errors.Is(err, broker.ErrNegativeFromHeight):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		return err
	}
}

// Codec returns the gRPC codec the stream messages need, because their time fields are not what the default protobuf codec reflects on; a client forces it with grpc.ForceCodecV2.
func Codec() encoding.CodecV2 {
	return gogoCodec{}
}

// NewServer returns a gRPC server that serves service with Codec.
func NewServer(service *Service) *grpc.Server {
	server := grpc.NewServer(grpc.ForceServerCodecV2(Codec()))
	streamv1.RegisterStreamServer(server, service)
	return server
}

type gogoMessage interface {
	Marshal() ([]byte, error)
	Unmarshal([]byte) error
}

type gogoCodec struct{}

var _ encoding.CodecV2 = gogoCodec{}

func (gogoCodec) Name() string { return "proto" }

func (gogoCodec) Marshal(value any) (mem.BufferSlice, error) {
	message, ok := value.(gogoMessage)
	if !ok {
		return nil, status.Errorf(codes.Internal, "%T is not a gogoproto message", value)
	}
	payload, err := message.Marshal()
	if err != nil {
		return nil, err
	}
	return mem.BufferSlice{mem.SliceBuffer(payload)}, nil
}

func (gogoCodec) Unmarshal(data mem.BufferSlice, value any) error {
	message, ok := value.(gogoMessage)
	if !ok {
		return status.Errorf(codes.Internal, "%T is not a gogoproto message", value)
	}
	return message.Unmarshal(data.Materialize())
}
