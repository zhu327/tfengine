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
