package protomcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// invokeStream calls an annotated server-streaming RPC and returns every
// message it sent in one result, {"messages": [...]}: an MCP tool call has one
// answer. When the stream fails, what had arrived is returned after the error,
// since it may describe changes already made.
func invokeStream(ctx context.Context, cc grpc.ClientConnInterface, method protoreflect.MethodDescriptor, fullMethod string, req proto.Message, name string) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	messages := []json.RawMessage{}
	err := receiveAll(ctx, cc, method, fullMethod, req, func(m proto.Message) error {
		if isKeepalive(m.ProtoReflect()) {
			return nil
		}
		out, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
		if err != nil {
			return fmt.Errorf("protomcp: marshal %s response: %w", name, err)
		}
		messages = append(messages, out)
		return nil
	})
	body, merr := json.Marshal(map[string]any{"messages": messages})
	if merr != nil {
		return nil, fmt.Errorf("protomcp: marshal %s response: %w", name, merr)
	}
	content := &mcp.TextContent{Text: string(body)}
	if err == nil {
		return &mcp.CallToolResult{Content: []mcp.Content{content}}, nil
	}
	result := rpcErrorResult(err)
	if len(messages) > 0 {
		result.Content = append(result.Content, content)
	}
	return result, nil
}

func receiveAll(ctx context.Context, cc grpc.ClientConnInterface, method protoreflect.MethodDescriptor, fullMethod string, req proto.Message, each func(proto.Message) error) error {
	stream, err := cc.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, fullMethod, grpc.MaxCallRecvMsgSize(maxResponseBytes))
	if err != nil {
		return err
	}
	if err := stream.SendMsg(req); err != nil {
		return err
	}
	if err := stream.CloseSend(); err != nil {
		return err
	}
	total := 0
	for {
		msg := dynamicpb.NewMessage(method.Output())
		if err := stream.RecvMsg(msg); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if total += proto.Size(msg); total > maxResponseBytes {
			return fmt.Errorf("protomcp: the response of %s is larger than %d bytes", fullMethod, maxResponseBytes)
		}
		if err := each(msg); err != nil {
			return err
		}
	}
}

// isKeepalive reports a message that only holds an empty message, the form a
// heartbeat takes.
func isKeepalive(m protoreflect.Message) bool {
	fields, empty := 0, true
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		fields++
		empty = fd.Message() != nil && !fd.IsList() && !fd.IsMap() && proto.Size(v.Message().Interface()) == 0
		return empty
	})
	return fields == 1 && empty
}
