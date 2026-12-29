mock_provider "aws" {
  override_during = plan

  mock_resource "aws_s3_bucket" {
    defaults = { arn = "arn:aws:s3:::insiste-state-123456789012" }
  }
  mock_resource "aws_iam_openid_connect_provider" {
    defaults = { arn = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com" }
  }
  mock_resource "aws_iam_role" {
    defaults = { arn = "arn:aws:iam::123456789012:role/mock" }
  }
  mock_resource "aws_sns_topic" {
    defaults = { arn = "arn:aws:sns:us-east-1:123456789012:insiste-alerts" }
  }
}

variables {
  account_id     = "123456789012"
  alert_email    = "someone@example.com"
  github_repo_id = 42
}

run "deploy_trust" {
  command = plan

  assert {
    condition = jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Condition.StringEquals == {
      "token.actions.githubusercontent.com:aud" = "sts.amazonaws.com"
      "token.actions.githubusercontent.com:sub" = "repo:guttovms@138144715/insiste@42:ref:refs/heads/main"
    }
    error_message = "Only the main branch of this repository can deploy."
  }
}

run "deploy_permissions" {
  command = plan

  assert {
    condition = alltrue(flatten([for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      [for action in s.Action : action != "*" && (action == "iam:PassRole" || !startswith(action, "iam:")) && !startswith(action, "ssm:")]
    ]))
    error_message = "The deploy cannot change roles or read secrets directly."
  }
  assert {
    condition = toset(flatten([for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Resource if alltrue([for action in s.Action : endswith(action, "Object")])
      ])) == toset([
      "arn:aws:s3:::insiste-state-123456789012/app/terraform.tfstate",
      "arn:aws:s3:::insiste-state-123456789012/app/terraform.tfstate.tflock",
    ])
    error_message = "The deploy cannot touch the state of the account."
  }
  assert {
    condition = alltrue(flatten([for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      [for action in s.Action : !contains(["dynamodb:GetItem", "dynamodb:Query", "dynamodb:Scan", "dynamodb:*", "sqs:ReceiveMessage", "sqs:*", "lambda:InvokeFunction", "lambda:*"], action)]
    ]))
    error_message = "The deploy does not read notices or call the functions directly."
  }
}

run "runtime_permissions" {
  command = plan

  assert {
    condition = alltrue(flatten([for name, role in aws_iam_role_policy.runtime :
      [for s in jsondecode(role.policy).Statement : [for value in concat(s.Action, s.Resource) : value != "*" && !endswith(value, ":*") || startswith(value, "arn:aws:logs:")]]
    ]))
    error_message = "A function only reaches what it names."
  }
  assert {
    condition     = !strcontains(aws_iam_role_policy.runtime["breaker"].policy, "ssm:") && !strcontains(aws_iam_role_policy.runtime["intake"].policy, "dynamodb:")
    error_message = "The breaker has no secrets and the intake has no history."
  }
}

run "budget" {
  command = plan

  assert {
    condition     = one(aws_budgets_budget.zero.notification).threshold <= 0.01 && one(aws_budgets_budget.zero.notification).threshold_type == "ABSOLUTE_VALUE"
    error_message = "The first cent must send an email."
  }
}
