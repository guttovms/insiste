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
