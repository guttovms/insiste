locals {
  fourteen_days = 14 * 24 * 60 * 60
  one_mebibyte  = 1024 * 1024
}

resource "aws_sqs_queue" "dead" {
  name                      = "insiste-dead"
  max_message_size          = local.one_mebibyte
  message_retention_seconds = local.fourteen_days
}

resource "aws_sqs_queue" "notices" {
  name                       = "insiste"
  max_message_size           = local.one_mebibyte
  message_retention_seconds  = local.fourteen_days
  visibility_timeout_seconds = 6 * local.delivery_timeout
  receive_wait_time_seconds  = 20

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.dead.arn
    maxReceiveCount     = 150
  })
}
