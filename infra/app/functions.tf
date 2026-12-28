locals {
  delivery_timeout   = 30
  public_concurrency = 10

  secrets = {
    STRIPE_WEBHOOK_SECRET_PARAMETER  = "/insiste/stripe-webhook-secret"
    SHOPIFY_WEBHOOK_SECRET_PARAMETER = "/insiste/shopify-webhook-secret"
  }
}

module "intake" {
  source = "./function"

  name               = "intake"
  account_id         = var.account_id
  build              = var.build
  timeout            = 10
  public             = true
  public_concurrency = local.public_concurrency
  environment        = merge(local.secrets, { INSISTE_QUEUE_URL = aws_sqs_queue.notices.url })
}

module "shop" {
  source = "./function"

  name               = "shop"
  account_id         = var.account_id
  build              = var.build
  timeout            = 10
  public             = true
  public_concurrency = local.public_concurrency
  environment        = local.secrets
}

module "delivery" {
  source = "./function"

  name       = "delivery"
  account_id = var.account_id
  build      = var.build
  timeout    = local.delivery_timeout
  environment = merge(local.secrets, {
    INSISTE_QUEUE_URL  = aws_sqs_queue.notices.url
    INSISTE_TABLE      = aws_dynamodb_table.history.name
    STRIPE_TARGET_URL  = "${module.shop.url}stripe"
    SHOPIFY_TARGET_URL = "${module.shop.url}shopify"
  })
}

resource "aws_lambda_event_source_mapping" "delivery" {
  event_source_arn        = aws_sqs_queue.notices.arn
  function_name           = module.delivery.arn
  batch_size              = 5
  function_response_types = ["ReportBatchItemFailures"]

  scaling_config {
    maximum_concurrency = 2
  }
}
