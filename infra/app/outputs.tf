output "intake_url" {
  value     = module.intake.url
  sensitive = true
}

output "queue_url" {
  value = aws_sqs_queue.notices.url
}

output "table" {
  value = aws_dynamodb_table.history.name
}
