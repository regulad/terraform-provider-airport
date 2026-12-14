# Admits HTTPS and a range of UDP ports to one host while
# airport_network.block_incoming_ipv6 blocks the rest.
resource "airport_ipv6_firewall" "this" {
  rules = [
    {
      description = "game server"
      host        = "2001:db8::1234"
      tcp_ports   = "8443"
      udp_ports   = "60000-60001"
    },
  ]
}
