resource "aws_cloudwatch_log_group" "this" {
  name              = "/aws/lambda/insiste-${var.name}"
  retention_in_days = 14
}

resource "aws_lambda_function" "this" {
  function_name    = "insiste-${var.name}"
  role             = "arn:aws:iam::${var.account_id}:role/insiste-${var.name}"
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  handler          = "bootstrap"
  filename         = "${var.build}/lambda.zip"
  source_code_hash = filebase64sha256("${var.build}/bootstrap")
  memory_size      = 256
  timeout          = var.timeout

  reserved_concurrent_executions = var.public ? var.public_concurrency : -1

  environment {
    variables = merge(var.environment, { INSISTE_FUNCTION = var.name })
  }

  depends_on = [aws_cloudwatch_log_group.this]

  lifecycle {
    ignore_changes = [reserved_concurrent_executions]
  }
}

resource "aws_lambda_function_url" "this" {
  count = var.public ? 1 : 0

  function_name      = aws_lambda_function.this.function_name
  authorization_type = "NONE"
  invoke_mode        = "RESPONSE_STREAM"
}
