# `terraform-provider-airport`

OpenTofu provider for the configuration of Apple AirPort base stations,
through the AirPort Configuration Protocol that AirPort Utility speaks.

| Resource                | What it manages, as AirPort Utility names it                                           |
| ----------------------- | -------------------------------------------------------------------------------------- |
| `airport_base_station`  | Base Station: its name and password                                                    |
| `airport_internet`      | Internet: Connect Using (DHCP, static, or PPPoE), DNS, IPv6, dynamic global hostname   |
| `airport_wireless`      | Wireless: Network Mode, the network's name, security and password, each band's channel |
| `airport_guest_network` | Wireless: Enable Guest Network, its name, security and password, and its addresses     |
| `airport_network`       | Network: Router Mode, access control and Network Options                               |
| `airport_ipv6_firewall` | Network: the IPv6 firewall's entries                                                   |
| `airport_timed_access`  | Network: Timed Access Control                                                          |

Each resource is a part of the configuration a base station has one of. It
imports the base station's existing settings, and destroying it only removes
it from state. The documentation for the provider and each of its resources is
in [`docs/`](docs/).

Functionality outside bridge mode is not implemented. The provider configures a
base station that bridges its clients onto the network its WAN port is on,
which hands out their addresses. What AirPort Utility offers only outside
bridge mode (the DHCP server's and NAT's settings, DHCP reservations, and port
mappings) has no resource, and a `router_mode` other than `bridge` is not
supported.

Tested against an AirPort Extreme 802.11ac (A1521) at firmware 7.9.1.

## Requirements

- [OpenTofu](https://opentofu.org) 1.11 or later, the first release with
  write-only attributes. Tested with 1.13.
- The base station's password.

## Installation

The provider is on no public registry. Builds are served from the mirror at
`https://opentofu.regulad.xyz/`, under the address
`registry.opentofu.org/regulad/airport`; see [`docs/index.md`](docs/index.md)
for the CLI configuration that reaches it.

## Development

Requires Go (the version in [`go.mod`](go.mod)), OpenTofu, `jq`, and
`golangci-lint`.

| Command              | What it does                                                                            |
| -------------------- | --------------------------------------------------------------------------------------- |
| `make build`         | Builds the provider                                                                     |
| `make test`          | Runs the unit tests                                                                     |
| `make testlive`      | Runs the live tests against a real base station; they change nothing                    |
| `make testlivewrite` | Runs the live write tests, which change a real base station's settings and restore them |
| `make lint`          | Lints the Go with `golangci-lint`                                                       |
| `make generate`      | Formats the examples and regenerates `docs/` from them, `templates/` and the schema     |
| `make docs-validate` | Checks `docs/` with tfplugindocs                                                        |

The docs are generated from the schema as OpenTofu reports it
([`tools/docs.sh`](tools/docs.sh)), so no Terraform binary is needed.

The live tests read `AIRPORT_HOST` and `AIRPORT_PASSWORD` from the environment.
`make testlive` signs in, reads properties, and sends changes to the base
station's dry run, which applies nothing. `make testlivewrite` changes the base
station's name and its 5 GHz channel, one at a time, and puts each back; a
radio change drops its Wi-Fi for a few seconds.

The ACP client in [`internal/acp`](internal/acp) is a Go port of
[`jackhumphries/airport-utility`](https://github.com/jackhumphries/airport-utility)'s
protocol code, under its MIT license
([`licenses/airport-utility-LICENSE.txt`](licenses/airport-utility-LICENSE.txt)).

## LLM usage

<!--AI_USAGE_DISCLOSED-->
Anthropic's Claude Code using the model Claude Opus 5.5 was used to accelerate
the iteration of this project.

## License

Free software, under the Mozilla Public License, version 2.0
([`LICENSE`](LICENSE)).
