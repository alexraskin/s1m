<div align="center">
<img height="300" alt="s1m logo" src="https://raw.githubusercontent.com/alexraskin/s1m/main/.github/assets/gopher.png">

# S1M

A TUI for AWS Parameter Store and Secrets Manager.

![Release](https://github.com/alexraskin/s1m/actions/workflows/release.yaml/badge.svg)
![Test](https://github.com/alexraskin/s1m/actions/workflows/test.yaml/badge.svg)

</div>

> This is a fork of [yumafuu/s1m](https://github.com/yumafuu/s1m) that adds Secrets Manager support and fuzzy search.

---

## Features

* Browse SSM parameters and Secrets Manager secrets as a tree (`Tab` to switch)
* Fuzzy search with fzf syntax
* Shows which region you're in, and `R` switches regions without restarting
* Read-only: s1m never creates, changes or deletes anything
* JSON secrets are pretty-printed
* Built for large accounts: the list fills in page by page; plain values load when you select an item, masked secrets only when you reveal or copy them
* Copy the value or name of a parameter or secret

## Installation

```bash
# Homebrew
brew install alexraskin/tap/s1m

# Go
go install github.com/alexraskin/s1m/cmd/s1m@latest

# Nix
nix run github:alexraskin/s1m
```

With Home Manager (flakes), add the input and the package:

```nix
# flake.nix
inputs.s1m.url = "github:alexraskin/s1m";

# home.nix
home.packages = [ inputs.s1m.packages.${pkgs.stdenv.hostPlatform.system}.default ];
```

## Usage

```bash
s1m                  # start on SSM
s1m -source sm       # start on Secrets Manager
```

Credentials and the starting region come from the standard AWS chain (`AWS_PROFILE`, `AWS_REGION`, SSO, ...). The current region (and profile) is shown at the top right. Press `R` to switch: pick from the list or type any region name. Regions you've already opened are kept loaded, so switching back is instant.

s1m only needs read access:

* SSM: `ssm:DescribeParameters`, `ssm:GetParameter`, and `ssm:ListTagsForResource` for tags (optional)
* Secrets Manager: `secretsmanager:ListSecrets`, `secretsmanager:GetSecretValue`
* `kms:Decrypt` on the keys behind SecureStrings and secrets encrypted with a customer-managed key

## Key Bindings

| Key             | Description                            |
|-----------------|----------------------------------------|
| `j` / `k`       | Move down / up                         |
| `g` / `G`       | Top / bottom                           |
| `h` / `l`       | Collapse / expand                      |
| `Tab`           | Switch between SSM and Secrets Manager |
| `R`             | Switch region                          |
| `/`             | Search                                 |
| `J` / `K`       | Scroll the value down / up             |
| `Ctrl+f` / `Ctrl+b` | Scroll the value a page down / up  |
| `v`             | Reveal / hide a masked value           |
| `c`             | Copy the value                         |
| `y`             | Copy the name                          |
| `r`             | Reload                                 |
| `?`             | Help                                   |
| `q`             | Quit                                   |

### Search

| Query     | Matches                           |
|-----------|-----------------------------------|
| `db pass` | fuzzy, all terms must match       |
| `'exact`  | substring                         |
| `^prod`   | prefix                            |
| `key$`    | suffix                            |
| `!stage`  | excludes names containing `stage` |

Lowercase terms are case-insensitive. A term with an uppercase letter is case-sensitive.

In search, `Esc` moves from the query to the results. Press `Esc` again to jump to the selected item in the tree.

## Development

The toolchain is managed with [mise](https://mise.jdx.dev):

```bash
mise install
mise run build   # bin/s1m
mise run test
mise run lint
```

---

## Icon

- Make with [GopherKon](https://www.quasilyte.dev/gopherkon/)
