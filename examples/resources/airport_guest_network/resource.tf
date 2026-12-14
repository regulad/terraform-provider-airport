variable "guest_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "airport_guest_network" "this" {
  enabled  = true
  name     = "Example Guests"
  security = "wpa2-personal"

  # Raise password_wo_version to write password_wo.
  password_wo         = var.guest_password
  password_wo_version = 1
}
