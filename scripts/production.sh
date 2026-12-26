#!/bin/sh
# A real server (ADR-048, docs/PRODUCTION.md). To be started as root, in the folder of the repository.
#   production.sh setup DOMAIN VERSION   make .env with new passwords; the rest is to be filled in there
#   production.sh https                  get or renew the certificate for DOMAIN and everything below it
#   production.sh https CERTIFICATE KEY  use this one instead, both as PEM files
#   production.sh authority FILE         trust this authority too, such as that of your company
#   production.sh start                  start everything, or bring it up to date after a change of .env
#   production.sh timers                 let the server make backups, renew the certificate and start storage by itself
#   production.sh check [ADDRESS]        whether the server is ready; ADDRESS: as long as DOMAIN does not lead here
#   production.sh update VERSION         another version, newer or older, after a backup
set -eu
umask 077
# Gets the certificate; version 5.10.3
LEGO=goacme/lego@sha256:0fa29493509862be957ae838f71b1694dc62f57bd39deedad339b9d62d43bbf3
https=.https # private: for the proxy; public: the certificate, for the warning before it ends; authorities; acme: the account

setting() { sed -n "s/^$1=//p" .env; }

fail() { echo "$1" >&2; exit 1; }

folders() {
  mkdir -p $https/private $https/public $https/authorities $https/acme
  chmod 700 $https $https/private $https/acme
  chmod 755 $https/public $https/authorities
}

use() { # certificate, key: puts them in place if they fit together
  folders
  rm -rf $https/new # if somebody has interrupted this before
  mkdir $https/new
  cp "$1" $https/new/certificate.pem
  cp "$2" $https/new/key.pem
  # Only these two, because on a new server nothing else is there yet.
  if ! echo 'https://localhost {
    tls /https/certificate.pem /https/key.pem
  }' | docker run --rm -i --network none --tmpfs /config --tmpfs /data -v "$PWD/$https/new:/https:ro" "$(docker compose config --images proxy | grep '^caddy:')" caddy validate --config - --adapter caddyfile > /dev/null 2>&1; then
    rm -r $https/new
    fail "This certificate and this key do not fit together, or are no PEM files. Nothing was changed."
  fi
  install -m 644 $https/new/certificate.pem $https/public/website.pem
  mv $https/new/* $https/private/
  rmdir $https/new
  if [ -n "$(docker compose ps -q proxy)" ]; then
    docker compose exec -T proxy caddy reload --force --config /etc/caddy/production.Caddyfile --adapter caddyfile --address unix//config/admin.sock > /dev/null 2>&1
  fi
  echo "The website uses the new certificate."
}

https() {
  if [ $# -gt 0 ]; then
    [ $# = 2 ] && [ -r "$1" ] && [ -r "$2" ] || fail "Both files are needed: the certificate, and its key."
    use "$1" "$2"
    return
  fi
  domain=$(setting DMS_DOMAIN) provider=$(setting DMS_ACME_PROVIDER) email=$(setting DMS_ACME_EMAIL) server=$(setting DMS_ACME_SERVER)
  if [ -z "$provider" ]; then
    # The daily timer comes here too if somebody brings the certificate.
    [ -e $https/private/certificate.pem ] || fail "DMS_ACME_PROVIDER is empty in .env, and there is no certificate."
    echo "The certificate is not renewed by itself, because DMS_ACME_PROVIDER is empty."
    return
  fi
  [ -r .env.dns ] || fail "The account at $provider must be in .env.dns: see docs/PRODUCTION.md."
  folders
  # Host network: an authority in the company may only be known there.
  docker run --rm --network host -v "$PWD/$https/acme:/acme" -v "$PWD/$https/authorities:/authorities:ro" --env-file .env.dns "$LEGO" run --accept-tos \
    --path /acme --email "$email" --server "${server:-letsencrypt}" --dns "$provider" --domains "$domain" --domains "*.$domain" --cert.name website --no-random-sleep
  if cmp -s $https/acme/certificates/website.crt $https/private/certificate.pem; then
    echo "The certificate is still good."
  else
    use $https/acme/certificates/website.crt $https/acme/certificates/website.key
  fi
}

update() {
  version=${1#v}
  [ -z "$(git status --porcelain)" ] || fail "Files of the repository were changed here. An update would mix them: git status"
  git fetch --quiet --tags
  git rev-parse --quiet --verify "refs/tags/v$version" > /dev/null || fail "There is no version $version."
  echo "First a backup, then version $version instead of $(setting DMS_VERSION)."
  scripts/backup.sh run
  git checkout --quiet "v$version"
  exec scripts/production.sh changed "$version" # the script of that version
}

# Everything is in functions, because "update" replaces this file while it runs.
main() {
  cd "$(dirname "$0")/.."
  case "${1:-}" in
  setup)
    [ ! -e .env ] || fail ".env exists already."
    [ -n "${3:-}" ] || { sed -n '3p' scripts/production.sh; exit 1; }
    sed "s/@DOMAIN@/$2/g; s/@VERSION@/${3#v}/g" deployments/production/example.env > .env
    scripts/passwords.sh
    folders
    echo ".env has new passwords. Now fill in what is empty at its beginning: docs/PRODUCTION.md"
    return ;;
  esac
  [ -e .env ] && [ -n "$(setting DMS_DOMAIN)" ] || { sed -n '2,10p' scripts/production.sh; exit 1; }
  case "${1:-}" in
  https) shift; https "$@" ;;
  authority)
    folders
    grep -q 'BEGIN CERTIFICATE' "${2:?}" || fail "$2 is not a certificate."
    install -m 644 "$2" "$https/authorities/$(basename "$2")"
    echo "Programs that run already know it after: scripts/production.sh start --force-recreate"
    ;;
  start | changed)
    exec 9> /run/lock/dms # the timer for storage waits meanwhile
    flock 9
    if [ "$1" = changed ]; then
      { grep -v '^DMS_VERSION=' .env; echo "DMS_VERSION=$2"; } > .env.part
      mv .env.part .env
    fi
    for name in DMS_SMTP_HOST DMS_SMTP_FROM; do [ -n "$(setting $name)" ] || fail "$name is empty in .env."; done
    scripts/passwords.sh # a new version can need more of them
    folders
    [ -e $https/private/certificate.pem ] || fail "There is no certificate for the website: scripts/production.sh https"
    docker compose --profile images --profile tools pull --quiet --policy "$([ "$1" = changed ] && echo always || echo missing)" # while the old programs still run
    [ "$1" = start ] || set -- changed --force-recreate # Compose does not see that the content of a file is another one
    shift
    scripts/start.sh "$@"
    ;;
  timers)
    for file in deployments/production/systemd/*; do
      sed "s#@FOLDER@#$PWD#g" "$file" > "/etc/systemd/system/$(basename "$file")"
      chmod 644 "/etc/systemd/system/$(basename "$file")"
    done
    systemctl daemon-reload
    systemctl enable --quiet dms.service
    systemctl enable --quiet --now dms-storage.timer dms-backup.timer dms-note.timer dms-https.timer dms-compare.timer
    systemctl list-timers --no-pager 'dms-*'
    ;;
  check) shift; exec python3 scripts/production-check.py "$@" ;;
  update) update "${2:?the version}" ;;
  *) sed -n '2,10p' scripts/production.sh; exit 1 ;;
  esac
}

main "$@"
exit
