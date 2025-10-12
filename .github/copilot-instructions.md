# Copilot Instructions for terraform-provider-sqs

## Project Overview

- This is a Terraform provider built on the [Terraform Plugin Framework](https://github.com/hashicorp/terraform-plugin-framework).
- Its purpose is to provide sqs messaging at Terraform apply time
- Major components:
  - `internal/provider/`: Go code for resources, data sources, and provider logic.
  - `examples/`: Example Terraform configurations, organized for documentation and manual testing.
  - `docs/`: Generated documentation for provider, resources, and data sources.
  - `tools/`: Go module for development tooling.

## Key Workflows

- **Build the provider:**
  - Run `go install` from the project root to build the provider binary.
- **Add Go dependencies:**
  - Use `go get github.com/author/dependency` to add dependencies.
- **Test examples:**
  - Example `.tf` files in `examples/` can be run with the Terraform CLI for manual testing.
  - Only specific files are used for documentation generation (see `examples/README.md`).

## Project Conventions

- Resource and data source implementations are in `internal/provider/` and follow the Terraform Plugin Framework patterns.
- Example files for documentation must be named and placed as follows:
  - `examples/provider/provider.tf`
  - `examples/data-sources/<data source name>/data-source.tf`
  - `examples/resources/<resource name>/resource.tf`
- All other `.tf` files in `examples/` are ignored by the doc generator.
- Go version >= 1.23 is required.
- Terraform version >= 1.0 is required.

## Integration & Structure

- The provider is intended as a starting point for new providers—boilerplate code should be customized.
- Publishing to the Terraform Registry follows [HashiCorp's guide](https://developer.hashicorp.com/terraform/registry/providers/publishing).
- See [HashiCorp Developer docs](https://developer.hashicorp.com/terraform/tutorials/providers-plugin-framework) for framework-specific tutorials.

## Examples

- To add a new resource, create a Go file in `internal/provider/` and an example `.tf` in the appropriate `examples/resources/` subdirectory.
- To add a new data source, follow the same pattern in `internal/provider/` and `examples/data-sources/`.

## References

- `README.md` (project overview, requirements, build/test instructions)
- `examples/README.md` (example file conventions)
- `internal/provider/` (core provider logic)

## Important project-specific guidance for AI agents

- Initialize long-lived clients in `provider.Configure` and attach them to the provider instance (e.g. `p.SQS = sqsClient`). This centralizes credential/endpoint/role-assumption logic in one place.
- Ephemeral resources and data sources should not re-run AWS config loading or assume-role logic; they should use the provider's configured client (accessed from the provider instance or via an explicit injection you create when constructing resources). See `internal/provider/sqs_send_message_ephemeral_resource.go` for the intended usage pattern.

Example (what to implement in code):

- In `provider.Configure`: load AWS config, assume role if configured, create `sqsClient := sqs.NewFromConfig(cfg, ...)`, then `p.SQS = sqsClient` and attach it to the provider instance.
- In ephemeral resource `Open`: obtain the SQS client from the provider instance by wiring the provider into the resource at construction time (constructor injection), and call `sqsClient.SendMessage(...)` — do not accept region/profile/role_arn attributes on the resource.

Important: Do NOT set or rely on any package-level mutable container named `globalProviderData` (for example, do not assign `globalProviderData.SQS = p.SQS`). That pattern is disallowed in this repository because it hides mutable global state and causes hard-to-test code. Use the provider-held client or explicit injection instead.

Write your code like a senior engineer, not a fucking intern.

Reference files:

- `internal/provider/provider.go` — provider schema and `Configure` where AWS clients are built and stored.
- `internal/provider/sqs_send_message_ephemeral_resource.go` — example ephemeral resource that uses the provider-configured SQS client.
