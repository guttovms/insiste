locals {
  arn = {
    lambda     = "arn:aws:lambda:us-east-1:${var.account_id}"
    logs       = "arn:aws:logs:us-east-1:${var.account_id}:log-group:/aws/lambda"
    cloudwatch = "arn:aws:cloudwatch:us-east-1:${var.account_id}"
    queue      = "arn:aws:sqs:us-east-1:${var.account_id}:insiste"
    table      = "arn:aws:dynamodb:us-east-1:${var.account_id}:table/insiste"
    parameters = "arn:aws:ssm:us-east-1:${var.account_id}:parameter/insiste"
  }

  read_secrets = {
    Effect   = "Allow"
    Action   = ["ssm:GetParameters"]
    Resource = ["${local.arn.parameters}/stripe-webhook-secret", "${local.arn.parameters}/shopify-webhook-secret"]
  }

  runtime = {
    intake = [
      local.read_secrets,
      { Effect = "Allow", Action = ["sqs:SendMessage"], Resource = [local.arn.queue] },
    ]
    delivery = [
      local.read_secrets,
      {
        Effect   = "Allow"
        Action   = ["sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:ChangeMessageVisibility", "sqs:GetQueueAttributes"]
        Resource = [local.arn.queue]
      },
      { Effect = "Allow", Action = ["dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:UpdateItem"], Resource = [local.arn.table] },
    ]
    shop = [local.read_secrets]
    breaker = [
      {
        Effect   = "Allow"
        Action   = ["lambda:PutFunctionConcurrency"]
        Resource = ["${local.arn.lambda}:function:insiste-intake", "${local.arn.lambda}:function:insiste-shop"]
      },
    ]
  }
}

resource "aws_iam_role" "runtime" {
  for_each = local.runtime

  name = "insiste-${each.key}"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "lambda.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy" "runtime" {
  for_each = local.runtime

  name = "insiste"
  role = aws_iam_role.runtime[each.key].id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = concat(each.value, [{
      Effect   = "Allow"
      Action   = ["logs:CreateLogStream", "logs:PutLogEvents"]
      Resource = ["${local.arn.logs}/insiste-${each.key}:*"]
    }])
  })
}
