#!/usr/bin/env bash
set -euo pipefail

pin=4e49037ba49a3ebbce0ee60b91e8623e303bba34
source_repo=${1:-.}
version=$(node -p 'require("./package.json").version')
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
mkdir -p .scratch
root=$(mktemp -d .scratch/parity-reference.XXXXXXXX)
git -C "$source_repo" archive "$pin" native plugins | tar -x -C "$root"
cd "$root/native"
sed "/^\[workspace\.package\]$/,/^\[/s/^version = \"0\.11\.14\"$/version = \"$version\"/" Cargo.toml > Cargo.toml.new
sed "/^name = \"dmb-[a-z-]*\"$/{n;s/^version = \"0\.11\.14\"$/version = \"$version\"/; }" Cargo.lock > Cargo.lock.new
mv Cargo.toml.new Cargo.toml
mv Cargo.lock.new Cargo.lock
cargo build --release --locked --bin dmb --bin dmb-gate >&2
printf '%s\n' "$root/native/target/release"
