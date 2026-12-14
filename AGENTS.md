# Agent notes for `regulad/terraform-provider-airport`

An OpenTofu provider for the configuration of Apple AirPort base stations,
written for `regulad/homelab`'s AirPort Extreme. It speaks the AirPort
Configuration Protocol (ACP), which AirPort Utility speaks on TCP port 5009.
[README.md](README.md) says how to install and build it.

## Scope

- **Goal:** the settings AirPort Utility 6.3.9 offers for a base station, as
  resources that import its existing configuration, one per part of it: the
  Base Station, Internet, Wireless and Network tabs, with their Options
  dialogs, the guest network, the IPv6 firewall and timed access control.
  As Parker decided, a setting AirPort
  Utility doesn't offer for the model is out of scope, even where ACP carries
  it: for the AirPort Extreme 802.11ac that drops the NTP server, syslog level,
  firmware update check, and the radios' mode, multicast rate and wide
  channels.
- **Devices:** base stations that speak ACP version 2, the version
  `jackhumphries/airport-utility` calls `modern`. The README lists the models a
  release supports.
  `regulad/homelab`'s is an AirPort Extreme 802.11ac, Apple's product 120,
  at firmware 7.9.1, the last Apple released for it.
- **Bridge mode only:** as Parker decided, functionality outside bridge mode is
  not implemented, and the README says so. What AirPort Utility edits only
  outside bridge mode has no resource: the LAN address and DHCP server
  (`laIP`, `laSM`, `dhBg`, `dhEn`, `dhLe`, `dhMg`), NAT-PMP (`naFl`), the
  default host (`nDMZ`), DHCP reservations (`DRes`) and port mappings
  (`fire`). `router_mode` reads any mode, but only `bridge` is supported.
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
- **The profile (`Prof`, its `restoreProfile`) is the stored configuration;
  the live properties are runtime state.** They agree on every setting but
  two kinds: addresses learned at run time (`waIP`, `waRA`, `waSM`, `6Wad`, and
  `laIP`, which reads the WAN address in bridge mode); and choices the base
  station resolves, which the live `WiFi` radios show resolved: the channel
  automatic selection picked, the radio mode, multicast rate and wide
  channels in effect. AirPort Utility reads `restoreProfile`, `profiles` and
  `currentProfile`.
- **AirPort Utility's Update copies runtime values into the profile:** the
  leased WAN address, mask, router, and domain into the static fields (`waIP`,
  `waSM`, `waRA`, `waCD`), the bridge's address into `laIP`, the WAN's IPv6
  address into `6Wad`, and the 5 GHz radio's resolved `raMd`, `raMu`, `raWC`
  and `raCh`. So a setting that is dormant in the current mode can hold a
  runtime value. The resources read such a setting as null outside its mode
  and refuse to set it there: the static addresses outside `static`, the
  manual IPv6 ones outside `manually`, and PPPoE's connection outside `pppoe`
  (`planModeBound`, `onlyWhen`).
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
  Selection: Automatic. With it on, the profile's `raCh` is not the channel in
  use, which the live radio's is. `jackhumphries/airport-utility` writes
  automatic as `raCh` 1000.
- **Writes go through `acpd.parseDirtyPlist`, then `acpd.setDirtyPlist`,** as
  airport-utility's `write_dirty_settings` does, each changed top-level setting
  by name with the updated profile beside it. The first is a dry run, but it
  validates nothing: it accepts a malformed entry, or a string in place of a
  dictionary. Only a real write, read back, shows that a shape is right.
- **What a write needs to apply, on the AirPort Extreme 802.11ac at 7.9.1:** a
  top-level setting, a list setting included, applies from its name and the
  profile, at once. A radio setting, a guest network included, applies only
  with `WiFi` sent too, built from the profile's own: both radios
  re-initialize within 2 to 3 s, dropping Wi-Fi meanwhile, and automatic
  channel selection picks again. AirPort Utility's own Update restarts the
  base station instead.
- **A list's entry formats are the ones AirPort Utility writes,** captured from
  entries it added; the resources build new entries that way and keep the
  fields they don't model in entries they rewrite (`entryFor`).
- **One change at a time per base station:** each change reads the whole
  profile and writes it back, so the resources hold `Client.LockConfig` from
  reading the configuration to reading it back.
- **A wrong password and a throttled sign-in both answer -6754.** The client
  holds one session at a time per base station and retries a refused
  sign-in.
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
  framing and AES-CTR streams, `srp.go` the sign-in, `client.go` sessions,
  reads and writes, `values.go` the property types, `profile.go` the
  configuration (`Config`) and changes to it (`Changes`).
- `internal/provider/`: the provider and its resources, one file each.
  `singleton.go` is what every resource is built on, `common.go` the typed
  reads and mode-bound settings, `lists.go` the list settings' helpers.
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

`make build`, `make test`, `make testlive`, `make testlivewrite`, `make lint`,
`make generate` and `make docs-validate`, as the README's table describes.
The unit tests round-trip each list resource through a profile shaped as the
homelab's AirPort stores its own (`internal/provider/lists_test.go`).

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
