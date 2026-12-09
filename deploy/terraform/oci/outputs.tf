output "public_ip" {
  description = "Set it as the OCI_HOST repository variable."
  value       = oci_core_public_ip.host.ip_address
}
