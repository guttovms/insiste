variable "name" {
  type = string
}

variable "account_id" {
  type = string
}

variable "build" {
  type = string
}

variable "timeout" {
  type = number
}

variable "public" {
  type    = bool
  default = false
}

variable "public_concurrency" {
  type    = number
  default = 10
}

variable "environment" {
  type = map(string)
}
