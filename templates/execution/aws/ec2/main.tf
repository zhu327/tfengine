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

data "aws_ami" "ubuntu" {
  most_recent = true

  filter {
    name   = "name"
    values = [var.ami_filter]
  }

  filter {
    name   = "virtualization-type"
    values = ["hvm"]
  }

  owners = ["099720109477"] # Canonical
}

resource "aws_instance" "web" {
  ami           = data.aws_ami.ubuntu.id
  instance_type = var.instance_type

  tags = {
    Name = var.instance_name
  }
}

resource "aws_eip_association" "eip_assoc" {
  instance_id   = aws_instance.web.id
  allocation_id = aws_eip.example.id
}

resource "aws_eip" "example" {
  domain = "vpc"
}

output "instance_id" {
  value = aws_instance.web.id
}
