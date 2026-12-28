output "name" {
  value = aws_lambda_function.this.function_name
}

output "arn" {
  value = aws_lambda_function.this.arn
}

output "url" {
  value     = one(aws_lambda_function_url.this[*].function_url)
  sensitive = true
}
