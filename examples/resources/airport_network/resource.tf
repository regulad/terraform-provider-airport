# A base station that bridges its Wi-Fi networks onto the network its WAN
# port is on, which hands out the addresses.
resource "airport_network" "this" {
  router_mode = "bridge"
  nat_pmp     = false
}
