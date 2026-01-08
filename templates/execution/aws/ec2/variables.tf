variable "aws_region" {
  description = "AWS 区域"
  type        = string
  default     = "us-east-1"
}

variable "localstack_host" {
  description = "LocalStack 的主机地址"
  type        = string
  default     = "localhost"
}

variable "instance_type" {
  description = "EC2 实例类型"
  type        = string
  default     = "m5.large"
}

variable "instance_name" {
  description = "实例的名称标签"
  type        = string
  default     = "HelloWorld"
}

variable "ami_filter" {
  description = "用于搜索 AMI 的名称过滤字符串"
  type        = string
  default     = "ubuntu/images/hvm-ssd/ubuntu-trusty-14.04-amd64-server-20170727"
}