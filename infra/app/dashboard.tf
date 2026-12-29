locals {
  charts = [
    { title = "Notices", stat = "Sum", metrics = [["Insiste", "Received"], ["Insiste", "Delivered"], ["Insiste", "Failed"]] },
    { title = "Waiting in the queue", stat = "Maximum", metrics = [
      ["AWS/SQS", "ApproximateNumberOfMessagesNotVisible", "QueueName", aws_sqs_queue.notices.name],
      ["AWS/SQS", "ApproximateNumberOfMessagesVisible", "QueueName", aws_sqs_queue.notices.name],
    ] },
    { title = "Longest wait, in seconds", stat = "Maximum", metrics = [["Insiste", "WaitingAge"]] },
    { title = "Problems", stat = "Sum", metrics = [
      ["Insiste", "GaveUp"], ["Insiste", "Forged"], ["Insiste", "TooLarge"], ["Insiste", "DeliveryError"],
      ["AWS/Lambda", "Url5xxCount", "FunctionName", module.intake.name],
    ] },
    { title = "Calls to the public functions", stat = "Sum", metrics = [
      for name in values(local.public) : ["AWS/Lambda", "Invocations", "FunctionName", name]
    ] },
    { title = "Requests to the queue", stat = "Sum", metrics = [
      for metric in ["NumberOfEmptyReceives", "NumberOfMessagesReceived", "NumberOfMessagesSent", "NumberOfMessagesDeleted"] :
      ["AWS/SQS", metric, "QueueName", aws_sqs_queue.notices.name]
    ] },
  ]
}

resource "aws_cloudwatch_dashboard" "this" {
  dashboard_name = "insiste"
  dashboard_body = jsonencode({
    widgets = [for i, chart in local.charts : {
      type   = "metric"
      x      = 12 * (i % 2)
      y      = 6 * floor(i / 2)
      width  = 12
      height = 6
      properties = {
        title   = chart.title
        region  = "us-east-1"
        stat    = chart.stat
        period  = 300
        metrics = chart.metrics
      }
    }]
  })
}
