variable "wifi_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "airport_wifi_radio" "five_ghz" {
  radio        = 0
  network_name = "Example"
  security     = "wpa2-personal"
  radio_mode   = 10
  hidden       = false

  automatic_channel = true

  # Raise password_wo_version to write password_wo.
  password_wo         = var.wifi_password
  password_wo_version = 1
}
