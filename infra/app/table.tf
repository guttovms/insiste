resource "aws_dynamodb_table" "history" {
  name           = "insiste"
  billing_mode   = "PROVISIONED"
  read_capacity  = 15
  write_capacity = 15
  hash_key       = "pk"
  range_key      = "sk"

  dynamic "attribute" {
    for_each = ["pk", "sk", "open", "received_at"]
    content {
      name = attribute.value
      type = "S"
    }
  }

  global_secondary_index {
    name               = "open"
    read_capacity      = 10
    write_capacity     = 10
    projection_type    = "INCLUDE"
    non_key_attributes = ["state"]

    key_schema {
      attribute_name = "open"
      key_type       = "HASH"
    }

    key_schema {
      attribute_name = "received_at"
      key_type       = "RANGE"
    }
  }

  ttl {
    attribute_name = "expires_at"
    enabled        = true
  }
}
