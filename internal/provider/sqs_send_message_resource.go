// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &SendMessageResource{}
var _ resource.ResourceWithImportState = &SendMessageResource{}

func NewSendMessageResource() resource.Resource {
	return &SendMessageResource{}
}

// SendMessageResource defines the resource implementation.
type SendMessageResource struct {
	client *sqs.Client
}

// SendMessageResourceModel describes the resource data model.
type SendMessageResourceModel struct {
	QueueURL          types.String `tfsdk:"queue_url"`
	MessageBody       types.String `tfsdk:"message_body"`
	DelaySeconds      types.Int64  `tfsdk:"delay_seconds"`
	MessageGroupID    types.String `tfsdk:"message_group_id"`
	MessageDedupID    types.String `tfsdk:"message_deduplication_id"`
	MessageAttributes types.Map    `tfsdk:"message_attributes"`
	SystemAttributes  types.Map    `tfsdk:"message_system_attributes"`
	FIFO              types.Bool   `tfsdk:"fifo"`
	Triggers          types.Map    `tfsdk:"triggers"`

	// Result attributes
	Id                types.String `tfsdk:"id"`
	MessageID         types.String `tfsdk:"message_id"`
	MD5OfBody         types.String `tfsdk:"md5_of_body"`
	MD5OfMessageAttrs types.String `tfsdk:"md5_of_message_attributes"`
}

func (r *SendMessageResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_send_message"
}

func (r *SendMessageResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "Send a single SQS message at apply time. Useful for event-driven provisioning steps.",

		Attributes: map[string]schema.Attribute{
			"queue_url": schema.StringAttribute{
				MarkdownDescription: "Full SQS Queue URL.",
				Required:            true,
			},
			"message_body": schema.StringAttribute{
				MarkdownDescription: "Message body string.",
				Required:            true,
			},
			"delay_seconds": schema.Int64Attribute{
				MarkdownDescription: "Delivery delay in seconds (0-900).",
				Optional:            true,
			},
			"message_group_id": schema.StringAttribute{
				MarkdownDescription: "FIFO queue MessageGroupId (required for FIFO).",
				Optional:            true,
			},
			"message_deduplication_id": schema.StringAttribute{
				MarkdownDescription: "FIFO queue MessageDeduplicationId (defaults to body SHA if omitted by AWS when content-based deduplication enabled).",
				Optional:            true,
			},
			"message_attributes": schema.MapAttribute{
				ElementType:         types.StringType,
				MarkdownDescription: "Message attributes as string key/value.",
				Optional:            true,
			},
			"message_system_attributes": schema.MapAttribute{
				ElementType:         types.StringType,
				MarkdownDescription: "System attributes (most require permissions).",
				Optional:            true,
			},
			"fifo": schema.BoolAttribute{
				MarkdownDescription: "Set true for FIFO queue convenience; enforces validation.",
				Optional:            true,
			},
			"triggers": schema.MapAttribute{
				ElementType:         types.StringType,
				MarkdownDescription: "Map of arbitrary key/value pairs that, when changed, will force a message resend. Use this to trigger message sending without changing other configuration.",
				Optional:            true,
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Stable resource identifier (generated UUID, persists through updates).",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"message_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Returned SQS MessageId.",
			},
			"md5_of_body": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "MD5 digest of message body.",
			},
			"md5_of_message_attributes": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "MD5 digest of message attributes.",
			},
		},
	}
}

func (r *SendMessageResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	pdata, ok := req.ProviderData.(*ProviderData)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *ProviderData, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	r.client = pdata.SQS
}

func (r *SendMessageResource) sendMessage(ctx context.Context, data *SendMessageResourceModel, resp interface{}, isCreate bool) bool {
	// Use the configured client
	conn := r.client
	if conn == nil {
		switch v := resp.(type) {
		case *resource.CreateResponse:
			v.Diagnostics.AddError("SQS Client Missing", "The provider has not configured an SQS client; ensure the provider is configured before using this resource")
		case *resource.UpdateResponse:
			v.Diagnostics.AddError("SQS Client Missing", "The provider has not configured an SQS client; ensure the provider is configured before using this resource")
		}
		return false
	}

	queueURL := strings.TrimSpace(data.QueueURL.ValueString())
	if queueURL == "" {
		switch v := resp.(type) {
		case *resource.CreateResponse:
			v.Diagnostics.AddAttributeError(path.Root("queue_url"), "Invalid Queue URL", "queue_url must not be empty")
		case *resource.UpdateResponse:
			v.Diagnostics.AddAttributeError(path.Root("queue_url"), "Invalid Queue URL", "queue_url must not be empty")
		}
		return false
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
			switch v := resp.(type) {
			case *resource.CreateResponse:
				v.Diagnostics.AddAttributeError(path.Root("message_group_id"), "Missing FIFO Message Group", "message_group_id is required for FIFO queues")
			case *resource.UpdateResponse:
				v.Diagnostics.AddAttributeError(path.Root("message_group_id"), "Missing FIFO Message Group", "message_group_id is required for FIFO queues")
			}
			return false
		}
		input.MessageGroupId = aws.String(data.MessageGroupID.ValueString())
		if !data.MessageDedupID.IsNull() && data.MessageDedupID.ValueString() != "" {
			input.MessageDeduplicationId = aws.String(data.MessageDedupID.ValueString())
		}
	}

	// Perform send
	out, err := conn.SendMessage(ctx, input)
	if err != nil {
		switch v := resp.(type) {
		case *resource.CreateResponse:
			v.Diagnostics.AddError("SQS SendMessage Error", fmt.Sprintf("failed to send message: %s", err))
		case *resource.UpdateResponse:
			v.Diagnostics.AddError("SQS SendMessage Error", fmt.Sprintf("failed to send message: %s", err))
		}
		return false
	}

	// Set the stable resource ID only on create
	if isCreate {
		data.Id = types.StringValue(uuid.New().String())
	}
	// Always update the message-specific attributes
	data.MessageID = types.StringValue(aws.ToString(out.MessageId))
	data.MD5OfBody = types.StringValue(aws.ToString(out.MD5OfMessageBody))
	if out.MD5OfMessageAttributes != nil {
		data.MD5OfMessageAttrs = types.StringValue(*out.MD5OfMessageAttributes)
	}

	return true
}

func (r *SendMessageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data SendMessageResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Send the message
	if !r.sendMessage(ctx, &data, resp, true) {
		return
	}

	// Write logs using the tflog package
	tflog.Trace(ctx, "sent SQS message", map[string]interface{}{
		"queue_url":  data.QueueURL.ValueString(),
		"message_id": data.MessageID.ValueString(),
	})

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SendMessageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data SendMessageResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// For this resource, Read is a no-op since we can't retrieve the sent message
	// The configuration is preserved as-is in the state
	tflog.Trace(ctx, "read SQS send message resource", map[string]interface{}{
		"id": data.Id.ValueString(),
	})

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SendMessageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data SendMessageResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Send the message again (update behavior)
	if !r.sendMessage(ctx, &data, resp, false) {
		return
	}

	// Write logs using the tflog package
	tflog.Trace(ctx, "updated SQS message", map[string]interface{}{
		"queue_url":  data.QueueURL.ValueString(),
		"message_id": data.MessageID.ValueString(),
	})

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SendMessageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data SendMessageResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Delete is a no-op for this resource since we can't "unsend" a message
	// The resource will be removed from state successfully
	tflog.Trace(ctx, "deleted SQS send message resource (no-op)", map[string]interface{}{
		"id": data.Id.ValueString(),
	})
}

func (r *SendMessageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
