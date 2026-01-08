terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~>5.0"
    }
  }
}

provider "aws" {
  s3_use_path_style           = false
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true

  # 动态生成 LocalStack 终端节点
  endpoints {
    apigateway     = "http://localhost:4566"
    apigatewayv2   = "http://localhost:4566"
    cloudformation = "http://localhost:4566"
    cloudwatch     = "http://localhost:4566"
    dynamodb       = "http://localhost:4566"
    ec2            = "http://localhost:4566"
    es             = "http://localhost:4566"
    elasticache    = "http://localhost:4566"
    firehose       = "http://localhost:4566"
    iam            = "http://localhost:4566"
    kinesis        = "http://localhost:4566"
    lambda         = "http://localhost:4566"
    rds            = "http://localhost:4566"
    redshift       = "http://localhost:4566"
    route53        = "http://localhost:4566"
    s3             = "http://s3.localhost.localstack.cloud:4566"
    secretsmanager = "http://localhost:4566"
    ses            = "http://localhost:4566"
    sns            = "http://localhost:4566"
    sqs            = "http://localhost:4566"
    ssm            = "http://localhost:4566"
    stepfunctions  = "http://localhost:4566"
    sts            = "http://localhost:4566"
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
      is_default            = vpc.main_route_table_id != null
      main_route_table_id   = vpc.main_route_table_id
      owner_id              = vpc.owner_id
      tags                  = vpc.tags
    }
  ]
}
