output "public_ip" {
  description = "Set it as the AWS_HOST repository variable."
  value       = aws_eip.host.public_ip
}

output "instance_id" {
  description = "Set it as the AWS_INSTANCE_ID repository variable, for the Demo power workflow."
  value       = aws_instance.host.id
}

output "backup_bucket" {
  description = "Set it as the BACKUP_BUCKET repository variable."
  value       = aws_s3_bucket.backups.id
}

output "github_role_arn" {
  description = "Set it as the AWS_ROLE_ARN repository variable."
  value       = aws_iam_role.github.arn
}
