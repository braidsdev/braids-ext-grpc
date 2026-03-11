package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/reflection/grpc_reflection_v1alpha"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

// Handler manages a lazy gRPC connection with reflection-based dynamic calls.
type Handler struct {
	mu   sync.Mutex
	conn *grpc.ClientConn
}

// NewHandler creates a new gRPC handler.
func NewHandler() *Handler {
	return &Handler{}
}

// getConn lazily dials the gRPC target.
func (h *Handler) getConn(target string) (*grpc.ClientConn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.conn != nil {
		return h.conn, nil
	}

	conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}
	h.conn = conn
	return h.conn, nil
}

// Fetch calls the gRPC method defined for the requested resource via server reflection.
func (h *Handler) Fetch(req Request) ([]map[string]any, error) {
	target := req.Config["target"]
	if target == "" {
		return nil, fmt.Errorf("missing config: target")
	}

	conn, err := h.getConn(target)
	if err != nil {
		return nil, err
	}

	if req.ConnDef == nil {
		return nil, fmt.Errorf("missing conn_def")
	}
	res, ok := req.ConnDef.Resources[req.Resource]
	if !ok {
		return nil, fmt.Errorf("unknown resource: %s", req.Resource)
	}
	if res.Service == "" || res.Method == "" {
		return nil, fmt.Errorf("resource %s requires service and method", req.Resource)
	}

	fullMethod := fmt.Sprintf("/%s/%s", res.Service, res.Method)

	// Use reflection to discover the method's input/output types.
	inputDesc, outputDesc, err := h.resolveMethod(conn, res.Service, res.Method)
	if err != nil {
		return nil, fmt.Errorf("resolve method: %w", err)
	}

	// Build input message from params using JSON -> protobuf dynamic message.
	inputMsg := dynamicpb.NewMessage(inputDesc)
	if req.Params != nil {
		paramBytes, err := json.Marshal(req.Params)
		if err != nil {
			return nil, fmt.Errorf("marshal params: %w", err)
		}
		if err := protojson.Unmarshal(paramBytes, inputMsg); err != nil {
			return nil, fmt.Errorf("unmarshal params to proto: %w", err)
		}
	}

	// Invoke the method.
	outputMsg := dynamicpb.NewMessage(outputDesc)
	if err := conn.Invoke(context.Background(), fullMethod, inputMsg, outputMsg); err != nil {
		return nil, fmt.Errorf("invoke: %w", err)
	}

	// Convert response to map.
	respBytes, err := protojson.Marshal(outputMsg)
	if err != nil {
		return nil, fmt.Errorf("marshal response: %w", err)
	}

	var result map[string]any
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	return []map[string]any{result}, nil
}

// resolveMethod uses server reflection to get input/output message descriptors.
func (h *Handler) resolveMethod(conn *grpc.ClientConn, service, method string) (protoreflect.MessageDescriptor, protoreflect.MessageDescriptor, error) {
	reflectClient := grpc_reflection_v1alpha.NewServerReflectionClient(conn)
	stream, err := reflectClient.ServerReflectionInfo(context.Background())
	if err != nil {
		return nil, nil, fmt.Errorf("reflection stream: %w", err)
	}
	defer stream.CloseSend()

	// Request file descriptor for the service.
	if err := stream.Send(&grpc_reflection_v1alpha.ServerReflectionRequest{
		MessageRequest: &grpc_reflection_v1alpha.ServerReflectionRequest_FileContainingSymbol{
			FileContainingSymbol: service,
		},
	}); err != nil {
		return nil, nil, fmt.Errorf("send reflection request: %w", err)
	}

	resp, err := stream.Recv()
	if err != nil {
		return nil, nil, fmt.Errorf("recv reflection response: %w", err)
	}

	fdResp := resp.GetFileDescriptorResponse()
	if fdResp == nil {
		return nil, nil, fmt.Errorf("no file descriptor response for service %s", service)
	}

	// Parse raw file descriptors into FileDescriptorProto messages.
	fdSet := &descriptorpb.FileDescriptorSet{}
	for _, fdBytes := range fdResp.GetFileDescriptorProto() {
		fd := &descriptorpb.FileDescriptorProto{}
		if err := proto.Unmarshal(fdBytes, fd); err != nil {
			return nil, nil, fmt.Errorf("unmarshal file descriptor: %w", err)
		}
		fdSet.File = append(fdSet.File, fd)
	}

	// Build resolved file descriptors using protodesc.
	files, err := protodesc.NewFiles(fdSet)
	if err != nil {
		return nil, nil, fmt.Errorf("build file descriptors: %w", err)
	}

	// Find the service descriptor.
	svcDesc, err := files.FindDescriptorByName(protoreflect.FullName(service))
	if err != nil {
		return nil, nil, fmt.Errorf("find service %s: %w", service, err)
	}

	svc, ok := svcDesc.(protoreflect.ServiceDescriptor)
	if !ok {
		return nil, nil, fmt.Errorf("%s is not a service", service)
	}

	// Find the method descriptor.
	methodDesc := svc.Methods().ByName(protoreflect.Name(method))
	if methodDesc == nil {
		return nil, nil, fmt.Errorf("method %s not found in service %s", method, service)
	}

	return methodDesc.Input(), methodDesc.Output(), nil
}

// Close shuts down the gRPC connection.
func (h *Handler) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conn != nil {
		h.conn.Close()
	}
}
