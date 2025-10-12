// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ensure AwsSqsProvider satisfies various provider interfaces.
var _ provider.Provider = &AwsSqsProvider{}
var _ provider.ProviderWithFunctions = &AwsSqsProvider{}
var _ provider.ProviderWithEphemeralResources = &AwsSqsProvider{}

// AwsSqsProvider defines the provider implementation and holds configured clients.
type AwsSqsProvider struct {
	// version is set to the provider version on release, "dev" when the
	// provider is built and ran locally, and "test" when running acceptance
	// testing.
	version string

	Cfg aws.Config
	Sqs *sqs.Client
}

// NOTE: Do not use package-level globals for provider clients. Resources should
// receive the provider instance via constructor injection. The provider instance
// will be passed to ephemeral resource constructors below.

// AssumeRoleModel describes the assume role configuration.
type AssumeRoleModel struct {
	RoleARN           types.String `tfsdk:"role_arn"`
	ExternalID        types.String `tfsdk:"external_id"`
	SessionName       types.String `tfsdk:"session_name"`
	Duration          types.String `tfsdk:"duration"`
	Tags              types.Map    `tfsdk:"tags"`
	TransitiveTagKeys types.List   `tfsdk:"transitive_tag_keys"`
}

// AwsSqsProviderModel describes the provider data model.
type AwsSqsProviderModel struct {
	Endpoint    types.String     `tfsdk:"endpoint"`
	Region      types.String     `tfsdk:"region"`
	Profile     types.String     `tfsdk:"profile"`
	AssumeRole  *AssumeRoleModel `tfsdk:"assume_role"`
	STSEndpoint types.String     `tfsdk:"sts_endpoint"`
	SQSEndpoint types.String     `tfsdk:"sqs_endpoint"`
}

// ProviderData is the data structure passed to resources and data sources.
type ProviderData struct {
	SQS *sqs.Client
	AWS aws.Config
}

func (p *AwsSqsProvider) Metadata(ctx context.Context, req provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "awssqs"
	resp.Version = p.version
}

func (p *AwsSqsProvider) Schema(ctx context.Context, req provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "Example provider attribute",
				Optional:            true,
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "AWS region (overrides AWS_REGION env var)",
				Optional:            true,
			},
			"profile": schema.StringAttribute{
				MarkdownDescription: "Shared config/credentials profile name (overrides AWS_PROFILE env var)",
				Optional:            true,
			},
			"assume_role": schema.SingleNestedAttribute{
				MarkdownDescription: "Configuration for assuming an IAM role via AWS STS",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"role_arn": schema.StringAttribute{
						MarkdownDescription: "ARN of the IAM role to assume",
						Required:            true,
					},
					"external_id": schema.StringAttribute{
						MarkdownDescription: "External ID to use when assuming the role",
						Optional:            true,
					},
					"session_name": schema.StringAttribute{
						MarkdownDescription: "Session name to use when assuming the role",
						Optional:            true,
					},
					"duration": schema.StringAttribute{
						MarkdownDescription: "Duration for the assumed role session (e.g., '1h', '30m')",
						Optional:            true,
					},
					"tags": schema.MapAttribute{
						ElementType:         types.StringType,
						MarkdownDescription: "Map of session tags to apply when assuming the role",
						Optional:            true,
					},
					"transitive_tag_keys": schema.ListAttribute{
						ElementType:         types.StringType,
						MarkdownDescription: "List of tag keys to pass as transitive session tags",
						Optional:            true,
					},
				},
			},
			"sts_endpoint": schema.StringAttribute{
				MarkdownDescription: "Custom STS endpoint override (useful for local testing)",
				Optional:            true,
			},
			"sqs_endpoint": schema.StringAttribute{
				MarkdownDescription: "Custom SQS endpoint override (useful for localstack/testing)",
				Optional:            true,
			},
		},
	}
}

func (p *AwsSqsProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var data AwsSqsProviderModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Configuration values are now available.
	// if data.Endpoint.IsNull() { /* ... */ }

	// Build AWS config
	var loadOpts []func(*awsconfig.LoadOptions) error
	if !data.Region.IsNull() && !data.Region.IsUnknown() {
		loadOpts = append(loadOpts, awsconfig.WithRegion(data.Region.ValueString()))
	}
	if !data.Profile.IsNull() && !data.Profile.IsUnknown() {
		loadOpts = append(loadOpts, awsconfig.WithSharedConfigProfile(data.Profile.ValueString()))
	}
	// Support custom endpoints via environment variables if provided directly, but prefer explicit config here
	if !data.STSEndpoint.IsNull() && !data.STSEndpoint.IsUnknown() {
		os.Setenv("AWS_STS_ENDPOINT", data.STSEndpoint.ValueString())
	}

	cfg, err := awsconfig.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		resp.Diagnostics.AddError("AWS Configuration Error", err.Error())
		return
	}

	// Assume role if assume_role block is provided
	if data.AssumeRole != nil && !data.AssumeRole.RoleARN.IsNull() && !data.AssumeRole.RoleARN.IsUnknown() {
		stsClient := sts.NewFromConfig(cfg, func(o *sts.Options) {
			if !data.STSEndpoint.IsNull() && !data.STSEndpoint.IsUnknown() {
				o.BaseEndpoint = aws.String(data.STSEndpoint.ValueString())
			}
		})

		optFns := []func(*stscreds.AssumeRoleOptions){}

		// External ID
		if !data.AssumeRole.ExternalID.IsNull() && !data.AssumeRole.ExternalID.IsUnknown() {
			eid := data.AssumeRole.ExternalID.ValueString()
			optFns = append(optFns, func(o *stscreds.AssumeRoleOptions) {
				o.ExternalID = &eid
			})
		}

		// Session name
		if !data.AssumeRole.SessionName.IsNull() && !data.AssumeRole.SessionName.IsUnknown() {
			sessionName := data.AssumeRole.SessionName.ValueString()
			optFns = append(optFns, func(o *stscreds.AssumeRoleOptions) {
				o.RoleSessionName = sessionName
			})
		}

		// Duration
		if !data.AssumeRole.Duration.IsNull() && !data.AssumeRole.Duration.IsUnknown() {
			durationStr := data.AssumeRole.Duration.ValueString()
			if duration, err := time.ParseDuration(durationStr); err == nil {
				optFns = append(optFns, func(o *stscreds.AssumeRoleOptions) {
					o.Duration = duration
				})
			} else {
				resp.Diagnostics.AddError("Invalid Duration",
					fmt.Sprintf("Invalid duration format '%s': %s", durationStr, err))
				return
			}
		}

		// Tags
		if !data.AssumeRole.Tags.IsNull() && len(data.AssumeRole.Tags.Elements()) > 0 {
			var tags []ststypes.Tag
			for k, v := range data.AssumeRole.Tags.Elements() {
				sv, ok := v.(types.String)
				if ok && !sv.IsNull() && !sv.IsUnknown() {
					tags = append(tags, ststypes.Tag{
						Key:   aws.String(k),
						Value: aws.String(sv.ValueString()),
					})
				}
			}
			if len(tags) > 0 {
				optFns = append(optFns, func(o *stscreds.AssumeRoleOptions) {
					o.Tags = tags
				})
			}
		}

		// Transitive tag keys
		if !data.AssumeRole.TransitiveTagKeys.IsNull() && len(data.AssumeRole.TransitiveTagKeys.Elements()) > 0 {
			var transitiveTagKeys []string
			for _, elem := range data.AssumeRole.TransitiveTagKeys.Elements() {
				sv, ok := elem.(types.String)
				if ok && !sv.IsNull() && !sv.IsUnknown() {
					transitiveTagKeys = append(transitiveTagKeys, sv.ValueString())
				}
			}
			if len(transitiveTagKeys) > 0 {
				optFns = append(optFns, func(o *stscreds.AssumeRoleOptions) {
					o.TransitiveTagKeys = transitiveTagKeys
				})
			}
		}

		creds := stscreds.NewAssumeRoleProvider(stsClient, data.AssumeRole.RoleARN.ValueString(), optFns...)
		cfg.Credentials = aws.NewCredentialsCache(creds)
	}

	// Create SQS client (with optional endpoint override)
	sqsClient := sqs.NewFromConfig(cfg, func(o *sqs.Options) {
		if !data.SQSEndpoint.IsNull() && !data.SQSEndpoint.IsUnknown() {
			o.BaseEndpoint = aws.String(data.SQSEndpoint.ValueString())
		}
	})

	// Attach client to provider instance.
	p.Sqs = sqsClient

	resp.DataSourceData = &ProviderData{SQS: sqsClient, AWS: cfg}
	resp.ResourceData = resp.DataSourceData
	resp.EphemeralResourceData = resp.DataSourceData
}

func (p *AwsSqsProvider) Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewSendMessageResource,
	}
}

func (p *AwsSqsProvider) EphemeralResources(ctx context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{
		NewSendMessageEphemeralResource,
	}
}

func (p *AwsSqsProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		// NewExampleDataSource,
	}
}

func (p *AwsSqsProvider) Functions(ctx context.Context) []func() function.Function {
	return []func() function.Function{
		// NewExampleFunction,
	}
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &AwsSqsProvider{
			version: version,
		}
	}
}
