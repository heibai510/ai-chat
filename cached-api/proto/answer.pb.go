// Code generated from answer.proto. DO NOT EDIT.
package proto

import (
	"context"
	"fmt"

	oldproto "github.com/golang/protobuf/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type AnswerEventType int32

const (
	AnswerEventType_ANSWER_EVENT_TYPE_UNSPECIFIED AnswerEventType = 0
	AnswerEventType_ANSWER_EVENT_TYPE_CONTENT     AnswerEventType = 1
	AnswerEventType_ANSWER_EVENT_TYPE_USAGE       AnswerEventType = 2
	AnswerEventType_ANSWER_EVENT_TYPE_ERROR       AnswerEventType = 3
	AnswerEventType_ANSWER_EVENT_TYPE_DONE        AnswerEventType = 4
)

func (x AnswerEventType) String() string { return fmt.Sprintf("AnswerEventType(%d)", x) }

type AnswerSource int32

const (
	AnswerSource_ANSWER_SOURCE_UNSPECIFIED AnswerSource = 0
	AnswerSource_ANSWER_SOURCE_CACHE       AnswerSource = 1
	AnswerSource_ANSWER_SOURCE_LLM         AnswerSource = 2
	AnswerSource_ANSWER_SOURCE_NONE        AnswerSource = 3
)

func (x AnswerSource) String() string { return fmt.Sprintf("AnswerSource(%d)", x) }

type AnswerRequest struct {
	RequestId     string `protobuf:"bytes,1,opt,name=request_id,json=requestId,proto3" json:"request_id,omitempty"`
	Domain        string `protobuf:"bytes,2,opt,name=domain,proto3" json:"domain,omitempty"`
	Question      string `protobuf:"bytes,3,opt,name=question,proto3" json:"question,omitempty"`
	SemanticQuery string `protobuf:"bytes,4,opt,name=semantic_query,json=semanticQuery,proto3" json:"semantic_query,omitempty"`
}

func (m *AnswerRequest) Reset()         { *m = AnswerRequest{} }
func (m *AnswerRequest) String() string { return oldproto.CompactTextString(m) }
func (*AnswerRequest) ProtoMessage()    {}
func (m *AnswerRequest) GetRequestId() string {
	if m != nil {
		return m.RequestId
	}
	return ""
}
func (m *AnswerRequest) GetDomain() string {
	if m != nil {
		return m.Domain
	}
	return ""
}
func (m *AnswerRequest) GetQuestion() string {
	if m != nil {
		return m.Question
	}
	return ""
}
func (m *AnswerRequest) GetSemanticQuery() string {
	if m != nil {
		return m.SemanticQuery
	}
	return ""
}

type TokenUsage struct {
	PromptTokens     int32 `protobuf:"varint,1,opt,name=prompt_tokens,json=promptTokens,proto3"`
	CompletionTokens int32 `protobuf:"varint,2,opt,name=completion_tokens,json=completionTokens,proto3"`
	TotalTokens      int32 `protobuf:"varint,3,opt,name=total_tokens,json=totalTokens,proto3"`
	SavedTokens      int32 `protobuf:"varint,4,opt,name=saved_tokens,json=savedTokens,proto3"`
}

func (m *TokenUsage) Reset()         { *m = TokenUsage{} }
func (m *TokenUsage) String() string { return oldproto.CompactTextString(m) }
func (*TokenUsage) ProtoMessage()    {}

type ErrorDetail struct {
	Code      string `protobuf:"bytes,1,opt,name=code,proto3"`
	Message   string `protobuf:"bytes,2,opt,name=message,proto3"`
	Stage     string `protobuf:"bytes,3,opt,name=stage,proto3"`
	Retryable bool   `protobuf:"varint,4,opt,name=retryable,proto3"`
}

func (m *ErrorDetail) Reset()         { *m = ErrorDetail{} }
func (m *ErrorDetail) String() string { return oldproto.CompactTextString(m) }
func (*ErrorDetail) ProtoMessage()    {}

type AnswerEvent struct {
	Type    AnswerEventType `protobuf:"varint,1,opt,name=type,proto3,enum=cached_api.zvoice.com.AnswerEventType"`
	Content string          `protobuf:"bytes,2,opt,name=content,proto3"`
	Source  AnswerSource    `protobuf:"varint,3,opt,name=source,proto3,enum=cached_api.zvoice.com.AnswerSource"`
	Usage   *TokenUsage     `protobuf:"bytes,4,opt,name=usage,proto3"`
	Error   *ErrorDetail    `protobuf:"bytes,5,opt,name=error,proto3"`
}

func (m *AnswerEvent) Reset()         { *m = AnswerEvent{} }
func (m *AnswerEvent) String() string { return oldproto.CompactTextString(m) }
func (*AnswerEvent) ProtoMessage()    {}
func (m *AnswerEvent) GetType() AnswerEventType {
	if m != nil {
		return m.Type
	}
	return 0
}
func (m *AnswerEvent) GetContent() string {
	if m != nil {
		return m.Content
	}
	return ""
}
func (m *AnswerEvent) GetSource() AnswerSource {
	if m != nil {
		return m.Source
	}
	return 0
}
func (m *AnswerEvent) GetUsage() *TokenUsage {
	if m != nil {
		return m.Usage
	}
	return nil
}
func (m *AnswerEvent) GetError() *ErrorDetail {
	if m != nil {
		return m.Error
	}
	return nil
}

type AnswerClient interface {
	AnswerStream(ctx context.Context, in *AnswerRequest, opts ...grpc.CallOption) (Answer_AnswerStreamClient, error)
}
type answerClient struct{ cc grpc.ClientConnInterface }

func NewAnswerClient(cc grpc.ClientConnInterface) AnswerClient { return &answerClient{cc} }
func (c *answerClient) AnswerStream(ctx context.Context, in *AnswerRequest, opts ...grpc.CallOption) (Answer_AnswerStreamClient, error) {
	stream, err := c.cc.NewStream(ctx, &Answer_ServiceDesc.Streams[0], "/cached_api.zvoice.com.Answer/AnswerStream", opts...)
	if err != nil {
		return nil, err
	}
	x := &answerAnswerStreamClient{stream}
	if err := x.ClientStream.SendMsg(in); err != nil {
		return nil, err
	}
	if err := x.ClientStream.CloseSend(); err != nil {
		return nil, err
	}
	return x, nil
}

type Answer_AnswerStreamClient interface {
	Recv() (*AnswerEvent, error)
	grpc.ClientStream
}
type answerAnswerStreamClient struct{ grpc.ClientStream }

func (x *answerAnswerStreamClient) Recv() (*AnswerEvent, error) {
	m := new(AnswerEvent)
	if err := x.ClientStream.RecvMsg(m); err != nil {
		return nil, err
	}
	return m, nil
}

type AnswerServer interface {
	AnswerStream(*AnswerRequest, Answer_AnswerStreamServer) error
	mustEmbedUnimplementedAnswerServer()
}
type UnimplementedAnswerServer struct{}

func (UnimplementedAnswerServer) AnswerStream(*AnswerRequest, Answer_AnswerStreamServer) error {
	return status.Error(codes.Unimplemented, "method AnswerStream not implemented")
}
func (UnimplementedAnswerServer) mustEmbedUnimplementedAnswerServer() {}
func RegisterAnswerServer(s grpc.ServiceRegistrar, srv AnswerServer) {
	s.RegisterService(&Answer_ServiceDesc, srv)
}

type Answer_AnswerStreamServer interface {
	Send(*AnswerEvent) error
	grpc.ServerStream
}
type answerAnswerStreamServer struct{ grpc.ServerStream }

func (x *answerAnswerStreamServer) Send(m *AnswerEvent) error { return x.ServerStream.SendMsg(m) }
func _Answer_AnswerStream_Handler(srv interface{}, stream grpc.ServerStream) error {
	m := new(AnswerRequest)
	if err := stream.RecvMsg(m); err != nil {
		return err
	}
	return srv.(AnswerServer).AnswerStream(m, &answerAnswerStreamServer{stream})
}

var Answer_ServiceDesc = grpc.ServiceDesc{ServiceName: "cached_api.zvoice.com.Answer", HandlerType: (*AnswerServer)(nil), Streams: []grpc.StreamDesc{{StreamName: "AnswerStream", Handler: _Answer_AnswerStream_Handler, ServerStreams: true}}, Metadata: "answer.proto"}

func init() {
	oldproto.RegisterType((*AnswerRequest)(nil), "cached_api.zvoice.com.AnswerRequest")
	oldproto.RegisterType((*TokenUsage)(nil), "cached_api.zvoice.com.TokenUsage")
	oldproto.RegisterType((*ErrorDetail)(nil), "cached_api.zvoice.com.ErrorDetail")
	oldproto.RegisterType((*AnswerEvent)(nil), "cached_api.zvoice.com.AnswerEvent")
}
