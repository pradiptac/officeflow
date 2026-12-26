#!/bin/sh
# Gives the images that were just built a version and stores them in a registry (docs/RELEASE.md). The workflow "Release"
# starts it after all checks.
#   release.sh VERSION REGISTRY     for example 1.0.0 ghcr.io/pradiptac/officeflow
set -eu
cd "$(dirname "$0")/.."
version=${1:?the version} registry=${2:?the registry}
echo "$version" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "A version looks like 1.0.0" >&2; exit 1; }
mkdir -p .build/release
: > .build/release/images.txt
for image in dms:dev dms-backup:dev dms-web:dev dms-reader:dev dms-opencloud:9.1.2; do
  target="$registry/$(echo "$image" | sed "s/:dev$/:$version/")"
  docker tag "$image" "$target"
  docker push --quiet "$target" > /dev/null
  docker image inspect "$target" --format '{{range .RepoDigests}}{{println .}}{{end}}' | grep "^${target%:*}@" >> .build/release/images.txt
done
cat .build/release/images.txt
