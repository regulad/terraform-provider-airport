# A base station that takes its address from DHCP and configures IPv6
# automatically, as AirPort Utility sets one up.
resource "airport_internet" "this" {
  connect_using           = "dhcp"
  ethernet_wan_port       = "automatic"
  ipv6_configure          = "automatically"
  ipv6_mode               = "router"
  global_hostname_enabled = false
}
