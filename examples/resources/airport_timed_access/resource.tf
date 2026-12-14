# Every client may join at any time, as AirPort Utility writes it; turn
# access control on with airport_network.access_control_enabled.
resource "airport_timed_access" "this" {
  default_access_times = ["t=0-0"]
  clients = [
    {
      description  = "tablet"
      mac_address  = "00:11:22:33:44:66"
      access_times = ["t=0-0"]
    },
  ]
}
