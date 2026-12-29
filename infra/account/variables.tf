variable "account_id" {
  type = string

  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "The AWS account number has 12 digits."
  }
}

variable "alert_email" {
  type      = string
  sensitive = true
}

variable "github_owner" {
  type    = string
  default = "guttovms"
}

variable "github_owner_id" {
  type    = number
  default = 138144715
}

variable "github_repo" {
  type    = string
  default = "insiste"
}

variable "github_repo_id" {
  type = number
}
