# Terraform Provider AWS SQS

A [Terraform](https://www.terraform.io) provider for AWS SQS messaging operations at apply time. Built on the [Terraform Plugin Framework](https://github.com/hashicorp/terraform-plugin-framework).

This provider enables sending SQS messages during Terraform operations, making it useful for event-driven provisioning workflows, notifications, and integration with external systems.

## Features

- **SQS Message Sending**: Send messages to SQS queues during `terraform apply`
- **FIFO Queue Support**: Full support for FIFO queues with message grouping and deduplication
- **Message Attributes**: Support for custom message attributes and system attributes
- **Assume Role Support**: Comprehensive AWS STS assume role configuration
- **Trigger-based Resending**: Force message resend using trigger attributes
- **Ephemeral Resources**: Send messages without persisting to Terraform state

## Resources

- `awssqs_send_message` - Send a message to an SQS queue (persistent resource)

## Ephemeral Resources

- `awssqs_send_message` - Send a message to an SQS queue (ephemeral, not stored in state)

## Requirements

- [Terraform](https://developer.hashicorp.com/terraform/downloads) >= 1.0
- [Go](https://golang.org/doc/install) >= 1.23

## Building The Provider

1. Clone the repository
1. Enter the repository directory
1. Build the provider using the Go `install` command:

```shell
go install
```

## Adding Dependencies

This provider uses [Go modules](https://github.com/golang/go/wiki/Modules).
Please see the Go documentation for the most up to date information about using Go modules.

To add a new dependency `github.com/author/dependency` to your Terraform provider:

```shell
go get github.com/author/dependency
go mod tidy
```

Then commit the changes to `go.mod` and `go.sum`.

## Using the provider

### Provider Configuration

```hcl
provider "awssqs" {
  region = "us-east-1"

  # Optional: Assume a role for SQS operations
  assume_role {
    role_arn     = "arn:aws:iam::123456789012:role/TerraformSQSRole"
    external_id  = "unique-external-id"
    session_name = "terraform-sqs-session"
    duration     = "1h"

    tags = {
      "Tool"        = "terraform"
      "Environment" = "production"
    }
  }
}
```

### Send a Message to SQS Queue

```hcl
resource "awssqs_send_message" "notification" {
  queue_url    = "https://sqs.us-east-1.amazonaws.com/123456789012/my-queue"
  message_body = "Deployment completed successfully"

  message_attributes = {
    "deployment_id" = var.deployment_id
    "environment"   = "production"
  }

  # Use triggers to force message resend when needed
  triggers = {
    timestamp = timestamp()
  }
}
```

### FIFO Queue Example

```hcl
resource "awssqs_send_message" "fifo_notification" {
  queue_url                = "https://sqs.us-east-1.amazonaws.com/123456789012/my-queue.fifo"
  message_body            = "Order processed: ${var.order_id}"
  message_group_id        = "order-updates"
  message_deduplication_id = var.order_id

  fifo = true

  message_attributes = {
    "order_status" = "completed"
    "customer_id"  = var.customer_id
  }
}
```

### Ephemeral Resource (No State Storage)

```hcl
ephemeral "awssqs_send_message" "temp_notification" {
  queue_url    = "https://sqs.us-east-1.amazonaws.com/123456789012/temp-queue"
  message_body = "Temporary notification"
}
```

## Developing the Provider

If you wish to work on the provider, you'll first need [Go](http://www.golang.org) installed on your machine (see [Requirements](#requirements) above).

To compile the provider, run `go install`. This will build the provider and put the provider binary in the `$GOPATH/bin` directory.

To generate or update documentation, run `make generate`.

In order to run the full suite of Acceptance tests, run `make testacc`.

_Note:_ Acceptance tests create real resources, and often cost money to run.

```shell
make testacc
```
