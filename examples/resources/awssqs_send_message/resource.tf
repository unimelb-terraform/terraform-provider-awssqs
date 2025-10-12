resource "awssqs_send_message" "example" {
  queue_url    = "https://sqs.us-east-1.amazonaws.com/123456789012/my-queue"
  message_body = "Hello from Terraform!"

  # Optional attributes
  delay_seconds = 0

  message_attributes = {
    "sender"      = "terraform"
    "environment" = "example"
  }

  # Triggers - change these values to force message resend
  triggers = {
    "timestamp" = "2024-09-25T10:00:00Z"
    "version"   = "1.0"
  }
}

# FIFO queue example
resource "awssqs_send_message" "fifo_example" {
  queue_url                = "https://sqs.us-east-1.amazonaws.com/123456789012/my-queue.fifo"
  message_body             = "Hello from Terraform FIFO!"
  message_group_id         = "terraform-group"
  message_deduplication_id = "unique-id-123"

  fifo = true

  message_attributes = {
    "type" = "notification"
  }

  # Force resend by updating the trigger value
  triggers = {
    "deployment_id" = "deploy-456"
  }
}