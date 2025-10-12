ephemeral "awssqs_send_message" "example" {
  queue_url    = "https://sqs.us-east-1.amazonaws.com/123456789012/my-queue"
  message_body = "Hello from Terraform!"

  # Optional attributes
  delay_seconds = 0

  message_attributes = {
    "sender"      = "terraform"
    "environment" = "example"
  }
}