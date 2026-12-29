locals {
  email = "arn:aws:sns:us-east-1:${var.account_id}:insiste-alerts"

  alerts = {
    gave-up = {
      description = "A notice was not delivered in time. Run \"insiste list\", fix the shop and resend."
      namespace   = "Insiste"
      metric      = "GaveUp"
    }
    too-large = {
      description = "A notice above the limit was refused. Get it from the dashboard of Stripe or Shopify."
      namespace   = "Insiste"
      metric      = "TooLarge"
    }
    forged = {
      description = "Five notices with a bad signature in one hour. Check whether the secret changed."
      namespace   = "Insiste"
      metric      = "Forged"
      threshold   = 5
      period      = 3600
    }
    intake-error = {
      description = "The intake answered 5xx, so Stripe or Shopify will try again. Read its log."
      namespace   = "AWS/Lambda"
      metric      = "Url5xxCount"
      dimensions  = { FunctionName = module.intake.name }
    }
    dead = {
      description = "A message was received 150 times and left the queue. Fix the cause and redrive it."
      namespace   = "AWS/SQS"
      metric      = "ApproximateNumberOfMessagesVisible"
      dimensions  = { QueueName = aws_sqs_queue.dead.name }
      statistic   = "Maximum"
    }
  }
}

resource "aws_cloudwatch_metric_alarm" "alert" {
  for_each = local.alerts

  alarm_name          = "insiste-${each.key}"
  alarm_description   = each.value.description
  namespace           = each.value.namespace
  metric_name         = each.value.metric
  dimensions          = try(each.value.dimensions, null)
  statistic           = try(each.value.statistic, "Sum")
  period              = try(each.value.period, 300)
  evaluation_periods  = 1
  comparison_operator = "GreaterThanOrEqualToThreshold"
  threshold           = try(each.value.threshold, 1)
  treat_missing_data  = "notBreaching"
  alarm_actions       = [local.email]
}

resource "aws_cloudwatch_metric_alarm" "delivery_error" {
  alarm_name          = "insiste-delivery-error"
  alarm_description   = "The delivery stopped or wrote an error. Messages stay in the queue. Read its log."
  evaluation_periods  = 1
  comparison_operator = "GreaterThanOrEqualToThreshold"
  threshold           = 1
  treat_missing_data  = "notBreaching"
  alarm_actions       = [local.email]

  metric_query {
    id          = "total"
    expression  = "FILL(stopped, 0) + FILL(written, 0)"
    label       = "Errors"
    return_data = true
  }

  metric_query {
    id = "stopped"
    metric {
      namespace   = "AWS/Lambda"
      metric_name = "Errors"
      dimensions  = { FunctionName = module.delivery.name }
      stat        = "Sum"
      period      = 300
    }
  }

  metric_query {
    id = "written"
    metric {
      namespace   = "Insiste"
      metric_name = "DeliveryError"
      stat        = "Sum"
      period      = 300
    }
  }
}
