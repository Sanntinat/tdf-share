variable "tenancy_ocid" {
  type = string
}

variable "compartment_id" {
  description = "Defaults to the root compartment (the tenancy)."
  type        = string
  default     = null
}

variable "region" {
  description = "Your home region: Always Free Ampere capacity only exists there."
  type        = string
}

variable "oci_profile" {
  type    = string
  default = "DEFAULT"
}

variable "availability_domain_index" {
  description = "Try another one if launching fails with 'Out of host capacity'."
  type        = number
  default     = 0
}

variable "ocpus" {
  type    = number
  default = 2
}

variable "memory_gb" {
  type    = number
  default = 12
}

variable "disk_gb" {
  description = "Always Free covers 200 GB of block storage in total."
  type        = number
  default     = 50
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

variable "monthly_budget_usd" {
  type    = number
  default = 1
}

variable "budget_email" {
  type = string
}
