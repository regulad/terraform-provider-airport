# Agent notes for `regulad/terraform-provider-airport`

An OpenTofu provider for the configuration of Apple AirPort base stations,
written for `regulad/homelab`'s AirPort Extreme. It speaks the AirPort
Configuration Protocol (ACP), which AirPort Utility speaks on TCP port 5009.
[README.md](README.md) says how to install and build it.

## Scope

- **Goal:** the settings AirPort Utility edits, as resources that import an
  existing base station's configuration: its network (Internet connection,
  DHCP, NAT, IPv6), its radios and Wi-Fi networks, access control, and its
  name, time and logging settings.
- **Devices:** base stations that speak ACP version 2, the version
  `jackhumphries/airport-utility` calls `modern`. The README lists the models a
  release supports.
  `regulad/homelab`'s is an AirPort Extreme 802.11ac, Apple's product 120,
  at firmware 7.9.1, the last Apple released for it.
- **Non-goals:** anything that isn't configuration (firmware updates,
  reboots, factory resets, logs, client lists), disks and file sharing, and
  AirPlay. ACP version 1 base stations, which `jackhumphries/airport-utility`
  handles in `legacy.py`, are out of scope.
- **Sign-in is SRP alone.** The client never falls back to ACP's older
  password obfuscation, which anyone on the path can reverse; `x56/airpyrt-tools`
  uses it everywhere but macOS.
- **Secrets are write-only attributes:** the base station's password, Wi-Fi
  passphrases and RADIUS secrets never reach state. That takes OpenTofu 1.11
  or later.

## Prior art

- **`jackhumphries/airport-utility`** at `79fa9d9a`, MIT: its `backend/` is
  ACP in Python's standard library alone. `acp.py` and `session.py` frame and
  encrypt the session, `srp.py` signs in, `cfb0.py` is the codec of ACP's
  request dictionaries, and `settings.py` maps AirPort Utility's settings to
  ACP properties. The provider's client is a Go port of it.
- **A ported file names the upstream file and function it ports** in its
  comments, and the project keeps the upstream notice in
  `licenses/airport-utility-LICENSE.txt`, byte for byte as published.
- **Its backend is the test oracle:** `tools/acp_vectors.py` runs it on fixed
  public inputs (RFC 5054's 1024-bit group, a made-up password, fixed random
  bytes) and writes `internal/acp/testdata/vectors.json`, which the Go tests
  check the SRP proof, session and AES keys, CFB0 encoding and header against.
  Its AES calls macOS's `CommonCrypto`; on Linux, put OpenSSL's `libcrypto`
  behind `backend.acp.CommonCryptoAES` to run its reads.
- `x56/airpyrt-tools` (archived) and `samuelthomas2774/node-acp` are references
  for property formats where airport-utility doesn't cover a property.

## Reading the base station

- **Apple's AirPort Utility 6.3.9 settles what a value means.** On macOS, it is
  `/System/Applications/Utilities/AirPort Utility.app`. Its
  `Contents/Resources/AirPortSettings.loctable` labels each setting and value
  (`raMd.6` is 802.11n (802.11b/g), `bsSM.5` WPA/WPA2 Personal), and
  `Settings_Table.plist` lays out its panes. Settings starting `bs` are its
  own, derived from ACP properties: disassembling its binary
  (`llvm-objdump --macho --arch arm64e -d`) shows which. Setting names appear
  in it as four-character codes built by `mov` and `movk`, or as one such code
  plus an offset. Cite it; never commit its files.
- **The stored profile isn't the live configuration.** The `Prof` property's
  `restoreProfile` is a snapshot of an earlier setup: on `regulad/homelab`'s
  base station it still held a WAN address it had left months before. Read
  the live properties instead.
- **Router mode is `raDS` (DHCP server) and `raNA` (NAT),** both readable live,
  as `samuelthomas2774/node-acp`'s property table names them.
  `jackhumphries/airport-utility` reads the stored
  profile's `bsRM`, or else `raTr`, which on a base station without `bsRM`
  reports DHCP and NAT for one in bridge mode. `naFl` is NAT-PMP, not NAT. In
  bridge mode `laIP` reads the WAN address, and the DHCP range is stored but
  unused.
- **The radios are the `WiFi` property's `radios` list,** read and written
  whole, each radio's own entry edited. `jackhumphries/airport-utility` writes flat radio
  keys (`raCh`, `raNm`) and copies each one into every radio of the stored
  profile, whatever band the radio is on. Writing keeps each integer's width.
- **`raCA` is automatic channel selection,** AirPort Utility's Radio Channel
  Selection: Automatic. With it on, `raCh` keeps the last channel set by
  hand while the radio runs on another: the homelab's 5 GHz radio has `raCh`
  132 and ran on 149. `jackhumphries/airport-utility` writes automatic as `raCh` 1000.
- **Writes go through `acpd.parseDirtyPlist`, then `acpd.setDirtyPlist`,** as
  airport-utility's `write_dirty_settings` does. The first is a dry run that
  validates without applying; `make testlive` sends the base station's own
  settings to it, unchanged.
- **Properties a base station lacks answer status -10,** and some answer -6772;
  the client reports both as a `PropertyError`.

## License

MPL-2.0, as Parker decided, in place of his usual AGPL-3.0-or-later. Each
source file opens with `SPDX-License-Identifier: MPL-2.0`. Ported code keeps
its upstream's MIT notice in `licenses/`, as the prior art above says.

## Layout

Go keeps code in packages at the module's root and under `internal/`, not in
`src/`.

- `main.go` serves the provider under the address `provider.Address`,
  `registry.opentofu.org/regulad/airport`.
- `internal/acp/`: the ACP client: `cfb0.go` the codec, `transport.go` the
  framing and AES-CTR streams, `srp.go` the sign-in, `client.go` reads and
  writes, `values.go` the property types.
- `internal/provider/`: the provider and its resources, one file each.
- `templates/` and `examples/` are the inputs from which tfplugindocs
  writes `docs/`, through `make generate`. Never edit `docs/` by hand.
- `tools/` is a module of its own, so that the dependencies of tfplugindocs
  stay out of the provider's `go.mod`. `tools/docs.sh` builds the provider and
  feeds tfplugindocs the schema `tofu providers schema -json` reports.
- In the root because their tools read them there: `go.mod` and `go.sum`,
  `GNUmakefile`, `.golangci.yml` (golangci-lint), `.pre-commit-config.yaml`
  and `git-conventional-commits.yaml` (pre-commit and the conventional-commits
  hook), and `terraform-registry-manifest.json`, the plugin protocol's
  manifest.

## Commands

`make build`, `make test`, `make testlive`, `make lint`, `make generate` and
`make docs-validate`, as the README's table describes.

## Releases

- **Semantic Versioning:** configurations program against the provider's
  schema, so a breaking change to it takes a major version.
- A release is a `v<version>` tag on `master`, with its entry in
  `CHANGELOG.md`. `regulad/opentofu-registry` builds it once its
  `providers.toml` names the version and the tag's commit, and serves it at
  `https://opentofu.regulad.xyz/`.

## Commits

Conventional Commits. The usual scopes: `acp` for the protocol client,
`provider`, a resource's or data source's name without the `airport_`
prefix, `docs`, `ci`, `deps`, `readme` and `agents` for this file.
