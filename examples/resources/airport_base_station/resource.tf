variable "base_station_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "airport_base_station" "this" {
  name = "Example AirPort Extreme"

  # Raise password_wo_version to write password_wo.
  password_wo         = var.base_station_password
  password_wo_version = 1
}
