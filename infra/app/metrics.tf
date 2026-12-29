locals {
  metrics = {
    Received      = { function = "intake", pattern = "{ $.msg = \"intake\" && $.status = 200 }" }
    Forged        = { function = "intake", pattern = "{ $.msg = \"intake\" && $.status = 401 }" }
    TooLarge      = { function = "intake", pattern = "{ $.msg = \"intake\" && $.status = 413 }" }
    Delivered     = { function = "delivery", pattern = "{ $.msg = \"attempt\" && $.state = \"delivered\" }" }
    Failed        = { function = "delivery", pattern = "{ $.msg = \"attempt\" && $.state != \"delivered\" }" }
    GaveUp        = { function = "delivery", pattern = "{ $.msg = \"attempt\" && $.state = \"gave_up\" }" }
    DeliveryError = { function = "delivery", pattern = "{ $.level = \"ERROR\" }" }
    WaitingAge    = { function = "delivery", pattern = "{ $.msg = \"attempt\" && $.state = \"pending\" }", value = "$.age_seconds" }
  }

  log_groups = {
    intake   = module.intake.log_group
    delivery = module.delivery.log_group
  }
}

resource "aws_cloudwatch_log_metric_filter" "this" {
  for_each = local.metrics

  name           = "insiste-${each.key}"
  log_group_name = local.log_groups[each.value.function]
  pattern        = each.value.pattern

  metric_transformation {
    namespace     = "Insiste"
    name          = each.key
    value         = try(each.value.value, "1")
    default_value = can(each.value.value) ? null : 0
  }
}
