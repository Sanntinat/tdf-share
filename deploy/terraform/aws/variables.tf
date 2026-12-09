variable "region" {
  type    = string
  default = "us-east-1"
}

variable "instance_type" {
  description = "Graviton instance. The stack needs about 3 GB of RAM, so 4 GB is the smallest that fits."
  type        = string
  default     = "t4g.medium"
}

variable "disk_gb" {
  type    = number
  default = 30
}

variable "ssh_public_keys" {
  description = "Public keys for the deploy user: yours and the one GitHub Actions uses."
  type        = list(string)
}

variable "ssh_cidrs" {
  description = "Ranges allowed to reach SSH. GitHub-hosted runners have no fixed range, so the deploy workflows need 0.0.0.0/0 (keys only, no passwords)."
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

variable "backup_retention_days" {
  type    = number
  default = 30
}

variable "create_github_oidc_provider" {
  description = "An account holds one GitHub OIDC provider. Set false if another project already created it."
  type        = bool
  default     = true
}

variable "github_subjects" {
  description = "OIDC subjects allowed to assume the role. GitHub may send the repository with its immutable IDs (owner@id/repo@id), so both forms are listed."
  type        = list(string)
  default = [
    "repo:Sanntinat/tdf-share:ref:refs/heads/main",
    "repo:Sanntinat/tdf-share:environment:production",
    "repo:Sanntinat@*/tdf-share@*:ref:refs/heads/main",
    "repo:Sanntinat@*/tdf-share@*:environment:production",
  ]
}

variable "monthly_budget_usd" {
  type    = number
  default = 25
}

variable "budget_email" {
  type = string
}
