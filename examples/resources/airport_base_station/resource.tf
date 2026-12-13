resource "airport_base_station" "this" {
  name                     = "Example AirPort Extreme"
  ntp_server               = "time.apple.com"
  syslog_level             = 5
  firmware_update_check    = true
  firmware_update_interval = 604800 # weekly
}
