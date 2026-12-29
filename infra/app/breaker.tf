locals {
  public = {
    intake = module.intake.name
    shop   = module.shop.name
  }
}

module "breaker" {
  source = "./function"

  name        = "breaker"
  account_id  = var.account_id
  build       = var.build
  timeout     = 10
  environment = { INSISTE_BREAKER_TARGETS = join(",", values(local.public)) }
}

resource "aws_cloudwatch_metric_alarm" "calls" {
  for_each = local.public

  alarm_name          = "insiste-${each.key}-calls"
  alarm_description   = "Too many calls in one hour. The breaker stops the public functions."
  namespace           = "AWS/Lambda"
  metric_name         = "Invocations"
  dimensions          = { FunctionName = each.value }
  statistic           = "Sum"
  period              = 3600
  evaluation_periods  = 1
  comparison_operator = "GreaterThanThreshold"
  threshold           = var.calls_per_hour
  treat_missing_data  = "notBreaching"

  alarm_actions = [
    module.breaker.arn,
    "arn:aws:sns:us-east-1:${var.account_id}:insiste-alerts",
  ]
}

resource "aws_lambda_permission" "alarm" {
  for_each = local.public

  statement_id   = "alarm-${each.key}"
  action         = "lambda:InvokeFunction"
  function_name  = module.breaker.name
  principal      = "lambda.alarms.cloudwatch.amazonaws.com"
  source_account = var.account_id
  source_arn     = aws_cloudwatch_metric_alarm.calls[each.key].arn
}
