# A base station that bridges its Wi-Fi networks onto the network its WAN
# port is on, which hands out the addresses.
resource "airport_network" "this" {
  router_mode            = "bridge"
  access_control_enabled = false
  block_incoming_ipv6    = true
  allow_teredo           = false
  allow_incoming_ipsec   = true
  igmp_snooping          = false
}
