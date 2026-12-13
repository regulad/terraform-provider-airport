# `terraform-provider-airport`

OpenTofu provider for the configuration of Apple AirPort base stations,
through the AirPort Configuration Protocol that AirPort Utility speaks.

| Resource               | What it manages                                                              |
| ---------------------- | ---------------------------------------------------------------------------- |
| `airport_base_station` | Its name, NTP server, log level, and firmware update check                   |
| `airport_internet`     | How its WAN port connects; DHCP only                                         |
| `airport_network`      | Its router mode, NAT-PMP and the DHCP server's range and lease time          |
| `airport_wifi_radio`   | One radio's Wi-Fi network: name, WPA Personal security, password and channel |

Each resource imports the base station's existing settings, and destroying one
only removes it from state. The documentation for the provider and each of its
resources is in [`docs/`](docs/).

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

| Command              | What it does                                                                         |
| -------------------- | ------------------------------------------------------------------------------------ |
| `make build`         | Builds the provider                                                                  |
| `make test`          | Runs the unit tests                                                                  |
| `make testlive`      | Runs the live tests against a real base station; they change nothing                 |
| `make lint`          | Lints the Go with `golangci-lint`                                                    |
| `make generate`      | Formats the examples and regenerates `docs/` from them, `templates/` and the schema  |
| `make docs-validate` | Checks `docs/` with tfplugindocs                                                     |

The docs are generated from the schema as OpenTofu reports it
([`tools/docs.sh`](tools/docs.sh)), so no Terraform binary is needed.

`make testlive` reads `AIRPORT_HOST` and `AIRPORT_PASSWORD` from the environment.
It signs in, reads properties, and sends the base station's own settings,
unchanged, to its dry run, which validates changes without applying them.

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
