mock_provider "aws" {
  override_during = plan

  mock_resource "aws_sqs_queue" {
    defaults = { arn = "arn:aws:sqs:us-east-1:123456789012:insiste", url = "https://sqs.test/insiste" }
  }
  mock_resource "aws_lambda_function" {
    defaults = { arn = "arn:aws:lambda:us-east-1:123456789012:function:mock" }
  }
  mock_resource "aws_lambda_function_url" {
    defaults = { function_url = "https://shop.test/" }
  }
  mock_resource "aws_cloudwatch_metric_alarm" {
    defaults = { arn = "arn:aws:cloudwatch:us-east-1:123456789012:alarm:mock" }
  }
}

variables {
  account_id = "123456789012"
  build      = "testdata"
}

run "free_quota" {
  command = plan

  assert {
    condition     = aws_dynamodb_table.history.billing_mode == "PROVISIONED"
    error_message = "Only provisioned capacity is free."
  }
  assert {
    condition     = aws_dynamodb_table.history.read_capacity + sum(aws_dynamodb_table.history.global_secondary_index[*].read_capacity) <= 25
    error_message = "The free quota covers 25 read units, indexes included."
  }
  assert {
    condition     = aws_dynamodb_table.history.write_capacity + sum(aws_dynamodb_table.history.global_secondary_index[*].write_capacity) <= 25
    error_message = "The free quota covers 25 write units, indexes included."
  }
}

run "history" {
  command = plan

  assert {
    condition     = aws_dynamodb_table.history.ttl[0].enabled && aws_dynamodb_table.history.ttl[0].attribute_name == "expires_at"
    error_message = "Customer data must expire."
  }
}

run "queue" {
  command = plan

  assert {
    condition     = aws_sqs_queue.notices.message_retention_seconds == 1209600 && aws_sqs_queue.dead.message_retention_seconds == 1209600
    error_message = "The queue must outlive the longest deadline, 13 days."
  }
  assert {
    condition     = aws_sqs_queue.notices.max_message_size == 1048576 && aws_sqs_queue.dead.max_message_size == 1048576
    error_message = "A notice of 350 KB grows to 470 KB in the queue, and the provider defaults to 256 KB."
  }
  assert {
    condition     = aws_lambda_event_source_mapping.delivery.batch_size * one(aws_lambda_event_source_mapping.delivery.scaling_config).maximum_concurrency <= local.public_concurrency
    error_message = "More deliveries at once than the shop accepts would be refused while it is open."
  }
  assert {
    condition     = aws_sqs_queue.notices.visibility_timeout_seconds >= 6 * local.delivery_timeout
    error_message = "AWS asks for six times the function timeout."
  }
  assert {
    condition     = jsondecode(aws_sqs_queue.notices.redrive_policy).maxReceiveCount >= 100
    error_message = "A notice is received about 80 times in 72 hours before it gives up."
  }
  assert {
    condition     = contains(aws_lambda_event_source_mapping.delivery.function_response_types, "ReportBatchItemFailures")
    error_message = "Without this, one pending notice sends its whole batch back."
  }
}

run "breaker" {
  command = plan

  assert {
    condition     = toset(keys(aws_cloudwatch_metric_alarm.calls)) == toset(["intake", "shop"])
    error_message = "Every public function needs an alarm."
  }
  assert {
    condition     = nonsensitive(module.delivery.url == null && module.breaker.url == null)
    error_message = "A public function outside the breaker has no limit."
  }
  assert {
    condition = alltrue([for alarm in aws_cloudwatch_metric_alarm.calls :
      contains(alarm.alarm_actions, module.breaker.arn) &&
      contains(alarm.alarm_actions, "arn:aws:sns:us-east-1:123456789012:insiste-alerts")
    ])
    error_message = "The alarm must stop the functions and send an email."
  }
  assert {
    condition     = sum([for alarm in aws_cloudwatch_metric_alarm.calls : alarm.threshold]) * 24 * 31 < 1000000
    error_message = "A month just below the limit must fit in the free million calls."
  }
}

run "observability" {
  command = plan

  assert {
    condition     = length(aws_cloudwatch_log_metric_filter.this) <= 10
    error_message = "The free quota covers 10 custom metrics."
  }
  assert {
    condition = (length(aws_cloudwatch_metric_alarm.calls) + length(aws_cloudwatch_metric_alarm.alert) +
    length([for query in aws_cloudwatch_metric_alarm.delivery_error.metric_query : query if length(query.metric) > 0])) <= 10
    error_message = "The free quota covers 10 alarm metrics, and each metric of an expression counts."
  }
  assert {
    condition = alltrue([for alarm in concat(values(aws_cloudwatch_metric_alarm.alert), [aws_cloudwatch_metric_alarm.delivery_error]) :
      contains(alarm.alarm_actions, "arn:aws:sns:us-east-1:123456789012:insiste-alerts") && alarm.treat_missing_data == "notBreaching"
    ])
    error_message = "Every alert must send an email, and silence is not a problem."
  }
  assert {
    condition = alltrue([for name in concat(
      [for alarm in aws_cloudwatch_metric_alarm.alert : alarm.metric_name if alarm.namespace == "Insiste"], ["DeliveryError"]
    ) : contains(keys(aws_cloudwatch_log_metric_filter.this), name)])
    error_message = "An alarm on a metric that nobody writes never fires."
  }
  assert {
    condition     = length(distinct(flatten([for chart in local.charts : [for metric in chart.metrics : join("/", metric)]]))) <= 50
    error_message = "The free dashboard covers 50 metrics."
  }
}

run "deploy_log" {
  command = plan

  assert {
    condition     = issensitive(output.intake_url)
    error_message = "The deploy log would tell strangers where to send calls."
  }
}

run "function_public" {
  command = plan

  module {
    source = "./function"
  }
  variables {
    name        = "intake"
    timeout     = 10
    public      = true
    environment = {}
  }

  assert {
    condition     = aws_lambda_function_url.this[0].invoke_mode == "RESPONSE_STREAM"
    error_message = "lambdaurl.Start only speaks the streaming mode."
  }
  assert {
    condition     = aws_lambda_function.this.reserved_concurrent_executions > 0
    error_message = "The alarm takes minutes. Until then, only this ceiling limits an abuse."
  }
}

run "function_private" {
  command = plan

  module {
    source = "./function"
  }
  variables {
    name        = "delivery"
    timeout     = 30
    environment = {}
  }

  assert {
    condition     = length(aws_lambda_function_url.this) == 0
    error_message = "Only the intake and the shop have an address."
  }
}
