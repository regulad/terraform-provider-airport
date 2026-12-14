variable "wifi_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "airport_wireless" "this" {
  network_mode   = "create"
  network_name   = "Example"
  security       = "wpa2-personal"
  hidden         = false
  region         = 0 # United States
  channel_2_4ghz = "automatic"
  channel_5ghz   = "automatic"

  # Raise password_wo_version to write password_wo.
  password_wo         = var.wifi_password
  password_wo_version = 1
}
