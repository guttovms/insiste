variable "account_id" {
  type = string

  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "The AWS account number has 12 digits."
  }
}

variable "build" {
  type    = string
  default = "../../build"
}

variable "calls_per_hour" {
  type    = number
  default = 600
}

variable "public_concurrency" {
  type    = number
  default = 10

  validation {
    condition     = var.public_concurrency > 0 || var.public_concurrency == -1
    error_message = "Use -1 only in an account whose own limit is too low to reserve executions."
  }
}
