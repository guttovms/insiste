output "state_bucket" {
  value = aws_s3_bucket.state.bucket
}

output "deploy_role" {
  value = aws_iam_role.deploy.arn
}
