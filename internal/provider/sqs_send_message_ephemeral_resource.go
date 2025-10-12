// Copyright (c) HashiCorp, Inc.

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	eschema "github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ensure interface compliance.
var _ ephemeral.EphemeralResource = &SendMessageEphemeralResource{}

// NewSendMessageEphemeralResource constructs the resource with a provider instance injected.
func NewSendMessageEphemeralResource() ephemeral.EphemeralResource {
	return &SendMessageEphemeralResource{}
}

// SendMessageEphemeralResource implements an ephemeral resource that sends one SQS message.
// It returns the message ID and MD5 digests so downstream config can reference them if needed.
type SendMessageEphemeralResource struct {
	client *sqs.Client
}

type SendMessageEphemeralResourceModel struct {
	QueueURL          types.String `tfsdk:"queue_url"`
	MessageBody       types.String `tfsdk:"message_body"`
	DelaySeconds      types.Int64  `tfsdk:"delay_seconds"`
	MessageGroupID    types.String `tfsdk:"message_group_id"`
	MessageDedupID    types.String `tfsdk:"message_deduplication_id"`
	MessageAttributes types.Map    `tfsdk:"message_attributes"`
	SystemAttributes  types.Map    `tfsdk:"message_system_attributes"`
	FIFO              types.Bool   `tfsdk:"fifo"`

	// Result attributes
	MessageID         types.String `tfsdk:"message_id"`
	MD5OfBody         types.String `tfsdk:"md5_of_body"`
	MD5OfMessageAttrs types.String `tfsdk:"md5_of_message_attributes"`
}

func (r *SendMessageEphemeralResource) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_send_message"
}

func (r *SendMessageEphemeralResource) Schema(ctx context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	resp.Schema = eschema.Schema{
		MarkdownDescription: "Send a single SQS message at apply time (ephemeral). Useful for event-driven provisioning steps.",
		Attributes: map[string]eschema.Attribute{
			"queue_url":                 eschema.StringAttribute{Required: true, MarkdownDescription: "Full SQS Queue URL."},
			"message_body":              eschema.StringAttribute{Required: true, MarkdownDescription: "Message body string."},
			"delay_seconds":             eschema.Int64Attribute{Optional: true, MarkdownDescription: "Delivery delay in seconds (0-900)."},
			"message_group_id":          eschema.StringAttribute{Optional: true, MarkdownDescription: "FIFO queue MessageGroupId (required for FIFO)."},
			"message_deduplication_id":  eschema.StringAttribute{Optional: true, MarkdownDescription: "FIFO queue MessageDeduplicationId (defaults to body SHA if omitted by AWS when content-based deduplication enabled)."},
			"message_attributes":        eschema.MapAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "Message attributes as string key/value."},
			"message_system_attributes": eschema.MapAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "System attributes (most require permissions)."},
			"fifo":                      eschema.BoolAttribute{Optional: true, MarkdownDescription: "Set true for FIFO queue convenience; enforces validation."},

			// Results
			"message_id":                eschema.StringAttribute{Computed: true, MarkdownDescription: "Returned SQS MessageId."},
			"md5_of_body":               eschema.StringAttribute{Computed: true, MarkdownDescription: "MD5 digest of message body."},
			"md5_of_message_attributes": eschema.StringAttribute{Computed: true, MarkdownDescription: "MD5 digest of message attributes."},
		},
	}
}

func (r *SendMessageEphemeralResource) Configure(ctx context.Context, req ephemeral.ConfigureRequest, resp *ephemeral.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	pdata, ok := req.ProviderData.(*ProviderData)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Ephemeral Resource Configure Type",
			fmt.Sprintf("Expected *ProviderData, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	client := pdata.SQS

	r.client = client

}

func (r *SendMessageEphemeralResource) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var data SendMessageEphemeralResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Use the configured client
	conn := r.client
	if conn == nil {
		resp.Diagnostics.AddError("SQS Client Missing", "The provider has not configured an SQS client; ensure the provider is configured before using this ephemeral resource")
		return
	}

	queueURL := strings.TrimSpace(data.QueueURL.ValueString())
	if queueURL == "" {
		resp.Diagnostics.AddAttributeError(path.Root("queue_url"), "Invalid Queue URL", "queue_url must not be empty")
		return
	}

	// Build SendMessageInput
	input := &sqs.SendMessageInput{
		QueueUrl:    aws.String(queueURL),
		MessageBody: aws.String(data.MessageBody.ValueString()),
	}
	if !data.DelaySeconds.IsNull() && data.DelaySeconds.ValueInt64() > 0 {
		// AWS SDK expects int32 DelaySeconds
		input.DelaySeconds = int32(data.DelaySeconds.ValueInt64())
	}
	if !data.MessageAttributes.IsNull() && len(data.MessageAttributes.Elements()) > 0 {
		attrs := map[string]sqstypes.MessageAttributeValue{}
		for k, av := range data.MessageAttributes.Elements() {
			sv, _ := av.(types.String)
			if sv.IsNull() || sv.IsUnknown() {
				continue
			}
			attrs[k] = sqstypes.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(sv.ValueString())}
		}
		if len(attrs) > 0 {
			input.MessageAttributes = attrs
		}
	}

	isFIFO := strings.HasSuffix(queueURL, ".fifo") || (!data.FIFO.IsNull() && data.FIFO.ValueBool())
	if isFIFO {
		if data.MessageGroupID.IsNull() || data.MessageGroupID.ValueString() == "" {
			resp.Diagnostics.AddAttributeError(path.Root("message_group_id"), "Missing FIFO Message Group", "message_group_id is required for FIFO queues")
			return
		}
		input.MessageGroupId = aws.String(data.MessageGroupID.ValueString())
		if !data.MessageDedupID.IsNull() && data.MessageDedupID.ValueString() != "" {
			input.MessageDeduplicationId = aws.String(data.MessageDedupID.ValueString())
		}
	}

	// Perform send
	out, err := conn.SendMessage(ctx, input)
	if err != nil {
		resp.Diagnostics.AddError("SQS SendMessage Error", fmt.Sprintf("failed to send message: %s", err))
		return
	}

	data.MessageID = types.StringValue(aws.ToString(out.MessageId))
	data.MD5OfBody = types.StringValue(aws.ToString(out.MD5OfMessageBody))
	if out.MD5OfMessageAttributes != nil {
		data.MD5OfMessageAttrs = types.StringValue(*out.MD5OfMessageAttributes)
	}

	resp.Diagnostics.Append(resp.Result.Set(ctx, &data)...)
}
