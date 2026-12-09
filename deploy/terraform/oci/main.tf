terraform {
  required_version = ">= 1.9"
  required_providers {
    oci = {
      source  = "oracle/oci"
      version = "~> 7.0"
    }
  }
}

# Credentials come from ~/.oci/config (oci setup config), profile DEFAULT.
provider "oci" {
  region              = var.region
  config_file_profile = var.oci_profile
}

locals {
  compartment_id = coalesce(var.compartment_id, var.tenancy_ocid)
  tags           = { Project = "tdf-share", ManagedBy = "terraform" }
}

data "oci_identity_availability_domains" "ads" {
  compartment_id = var.tenancy_ocid
}

data "oci_core_images" "ubuntu" {
  compartment_id           = local.compartment_id
  operating_system         = "Canonical Ubuntu"
  operating_system_version = "24.04"
  shape                    = "VM.Standard.A1.Flex"
  sort_by                  = "TIMECREATED"
  sort_order               = "DESC"
}

# Network

resource "oci_core_vcn" "main" {
  compartment_id = local.compartment_id
  cidr_blocks    = ["10.43.0.0/16"]
  display_name   = "tdf-share"
  dns_label      = "tdfshare"
  freeform_tags  = local.tags
}

resource "oci_core_internet_gateway" "main" {
  compartment_id = local.compartment_id
  vcn_id         = oci_core_vcn.main.id
  display_name   = "tdf-share"
}

resource "oci_core_route_table" "public" {
  compartment_id = local.compartment_id
  vcn_id         = oci_core_vcn.main.id
  display_name   = "tdf-share-public"
  route_rules {
    destination       = "0.0.0.0/0"
    network_entity_id = oci_core_internet_gateway.main.id
  }
}

resource "oci_core_security_list" "host" {
  compartment_id = local.compartment_id
  vcn_id         = oci_core_vcn.main.id
  display_name   = "tdf-share-host"

  egress_security_rules {
    destination = "0.0.0.0/0"
    protocol    = "all"
  }

  dynamic "ingress_security_rules" {
    for_each = [80, 443]
    content {
      source   = "0.0.0.0/0"
      protocol = "6"
      tcp_options {
        min = ingress_security_rules.value
        max = ingress_security_rules.value
      }
    }
  }

  ingress_security_rules {
    source   = "0.0.0.0/0"
    protocol = "17"
    udp_options {
      min = 443
      max = 443
    }
  }

  dynamic "ingress_security_rules" {
    for_each = var.ssh_cidrs
    content {
      source   = ingress_security_rules.value
      protocol = "6"
      tcp_options {
        min = 22
        max = 22
      }
    }
  }
}

resource "oci_core_subnet" "public" {
  compartment_id    = local.compartment_id
  vcn_id            = oci_core_vcn.main.id
  cidr_block        = "10.43.1.0/24"
  display_name      = "tdf-share-public"
  dns_label         = "public"
  route_table_id    = oci_core_route_table.public.id
  security_list_ids = [oci_core_security_list.host.id]
}

# Host: Ampere A1 inside the Always Free allowance (4 OCPU and 24 GB in total).

resource "oci_core_instance" "host" {
  compartment_id      = local.compartment_id
  availability_domain = data.oci_identity_availability_domains.ads.availability_domains[var.availability_domain_index].name
  display_name        = "tdf-share"
  shape               = "VM.Standard.A1.Flex"
  freeform_tags       = local.tags

  shape_config {
    ocpus         = var.ocpus
    memory_in_gbs = var.memory_gb
  }

  source_details {
    source_type             = "image"
    source_id               = data.oci_core_images.ubuntu.images[0].id
    boot_volume_size_in_gbs = var.disk_gb
  }

  create_vnic_details {
    subnet_id        = oci_core_subnet.public.id
    assign_public_ip = false
  }

  metadata = {
    user_data = base64encode(templatefile("${path.module}/../../host/cloud-init.yaml", {
      ssh_keys      = var.ssh_public_keys
      open_firewall = true
    }))
  }

  # A newer image or cloud-init must not replace a host that holds the data.
  lifecycle {
    ignore_changes = [source_details, metadata]
  }
}

data "oci_core_vnic_attachments" "host" {
  compartment_id = local.compartment_id
  instance_id    = oci_core_instance.host.id
}

data "oci_core_private_ips" "host" {
  vnic_id = data.oci_core_vnic_attachments.host.vnic_attachments[0].vnic_id
}

# Reserved, so the address survives stopping or recreating the instance.
resource "oci_core_public_ip" "host" {
  compartment_id = local.compartment_id
  lifetime       = "RESERVED"
  display_name   = "tdf-share"
  private_ip_id  = data.oci_core_private_ips.host.private_ips[0].id
}

# Cost guard: the host is free, so any spend at all is worth an email.

resource "oci_budget_budget" "monthly" {
  compartment_id = var.tenancy_ocid
  amount         = var.monthly_budget_usd
  reset_period   = "MONTHLY"
  target_type    = "COMPARTMENT"
  targets        = [local.compartment_id]
  display_name   = "tdf-share-monthly"
}

resource "oci_budget_alert_rule" "actual" {
  budget_id      = oci_budget_budget.monthly.id
  threshold      = 1
  threshold_type = "PERCENTAGE"
  type           = "ACTUAL"
  recipients     = var.budget_email
  display_name   = "any-spend"
  message        = "tdf-share: the Oracle Cloud account has started to spend money."
}
