terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~>5.0"
    }
  }
}

provider "aws" {
  region = var.aws_region

  s3_use_path_style           = false
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true

  # 动态生成 LocalStack 终端节点
  endpoints {
    apigateway     = "http://${var.localstack_host}:4566"
    apigatewayv2   = "http://${var.localstack_host}:4566"
    cloudformation = "http://${var.localstack_host}:4566"
    cloudwatch     = "http://${var.localstack_host}:4566"
    dynamodb       = "http://${var.localstack_host}:4566"
    ec2            = "http://${var.localstack_host}:4566"
    es             = "http://${var.localstack_host}:4566"
    elasticache    = "http://${var.localstack_host}:4566"
    firehose       = "http://${var.localstack_host}:4566"
    iam            = "http://${var.localstack_host}:4566"
    kinesis        = "http://${var.localstack_host}:4566"
    lambda         = "http://${var.localstack_host}:4566"
    rds            = "http://${var.localstack_host}:4566"
    redshift       = "http://${var.localstack_host}:4566"
    route53        = "http://${var.localstack_host}:4566"
    s3             = "http://s3.${var.localstack_host}.localstack.cloud:4566"
    secretsmanager = "http://${var.localstack_host}:4566"
    ses            = "http://${var.localstack_host}:4566"
    sns            = "http://${var.localstack_host}:4566"
    sqs            = "http://${var.localstack_host}:4566"
    ssm            = "http://${var.localstack_host}:4566"
    stepfunctions  = "http://${var.localstack_host}:4566"
    sts            = "http://${var.localstack_host}:4566"
  }
}

data "aws_vpcs" "all_vpcs" {}

data "aws_vpc" "vpc_detail" {
  for_each = toset(data.aws_vpcs.all_vpcs.ids)
  id       = each.value
}

output "all_vpc_details_list" {
  description = "所有 VPC 的详细信息（list）"
  value = [
    for vpc in data.aws_vpc.vpc_detail : {
      id                    = vpc.id
      arn                   = vpc.arn
      cidr_block            = vpc.cidr_block
      secondary_cidr_blocks = vpc.cidr_block_associations
      instance_tenancy      = vpc.instance_tenancy
      enable_dns_support    = vpc.enable_dns_support
      enable_dns_hostnames  = vpc.enable_dns_hostnames
      is_default            = vpc.default
      main_route_table_id   = vpc.main_route_table_id
      owner_id              = vpc.owner_id
      tags                  = vpc.tags
    }
  ]
}
