package protomcp

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	mcpv1 "github.com/lon9/minerva/proto/paas/mcp/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

func TestRequestMessageSaysBytesTakeBase64(t *testing.T) {
	method := pubsubv1.File_paas_pubsub_v1_pubsub_proto.Services().ByName("PubSubService").Methods().ByName(protoreflect.Name("PublishMessage"))

	_, err := requestMessage(method, &mcpv1.ToolOptions{}, "pub_sub_publish_message", []byte(`{"data":"hello, world"}`))

	if err == nil || !strings.Contains(err.Error(), "base64") {
		t.Fatalf("err = %v, want it to say bytes fields take base64", err)
	}
}

func TestInputSchemaMarksBytesAsBase64(t *testing.T) {
	request := (&pubsubv1.PublishMessageRequest{}).ProtoReflect().Descriptor()

	schema := toolInputSchema(request, "")

	if got := schema.Properties["data"].ContentEncoding; got != "base64" {
		t.Fatalf("data contentEncoding = %q, want base64", got)
	}
}
