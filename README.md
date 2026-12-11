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
* Create, edit and delete SSM parameters
* Secrets Manager is read-only. Values are fetched only when you select a secret, and JSON is pretty-printed
* Copy the value or name of a parameter or secret

## Installation

```bash
# Homebrew
brew install alexraskin/tap/s1m

# Go
go install github.com/alexraskin/s1m/cmd/s1m@latest
```

## Usage

```bash
s1m                  # start on SSM
s1m -source sm       # start on Secrets Manager
```

Credentials and region come from the standard AWS chain (`AWS_PROFILE`, `AWS_REGION`, SSO, ...).

## Key Bindings

| Key             | Description                            |
|-----------------|----------------------------------------|
| `j` / `k`       | Move down / up                         |
| `g` / `G`       | Top / bottom                           |
| `h` / `l`       | Collapse / expand                      |
| `Tab`           | Switch between SSM and Secrets Manager |
| `/`             | Search                                 |
| `v`             | Reveal / hide a masked value           |
| `c`             | Copy the value                         |
| `y`             | Copy the name                          |
| `i`             | Edit the parameter (SSM)               |
| `o`             | Create a parameter (SSM)               |
| `d`             | Delete the parameter (SSM)             |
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
