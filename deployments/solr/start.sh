#!/bin/sh
# Starts Solr with one core and two accounts: dms_search can only read, dms_index also write.
# Nobody can change settings through the network.
set -eu
: "${SOLR_SEARCH_PASSWORD:?}" "${SOLR_INDEX_PASSWORD:?}"
umask 077
home=/var/solr/data

# As Solr wants it: SHA-256 twice, with a salt.
credential() {
  salt=$(openssl rand -base64 32)
  hash=$({ printf %s "$salt" | openssl base64 -d -A; printf %s "$1"; } | openssl dgst -sha256 -binary | openssl dgst -sha256 -binary | openssl base64 -A)
  printf '%s %s' "$hash" "$salt"
}

# Solr may only read its own folder, so the settings are copied, again at every start.
mkdir -p "$home/documents" "$home/configsets"
cp -r /settings/. "$home/configsets/"
printf 'name=documents\nconfigSet=documents\n' > "$home/documents/core.properties"
cat > "$home/solr.xml" <<XML
<solr>
  <int name="maxBooleanClauses">1024</int>
  <bool name="hideStackTrace">true</bool>
</solr>
XML
cat > "$home/security.json" <<JSON
{
  "authentication": {
    "class": "solr.BasicAuthPlugin", "blockUnknown": false, "forwardCredentials": false,
    "credentials": { "dms_search": "$(credential "$SOLR_SEARCH_PASSWORD")", "dms_index": "$(credential "$SOLR_INDEX_PASSWORD")" }
  },
  "authorization": {
    "class": "solr.RuleBasedAuthorizationPlugin",
    "user-role": { "dms_search": "search", "dms_index": "index" },
    "permissions": [
      { "name": "health", "role": null },
      { "name": "read", "role": ["search", "index"] },
      { "name": "update", "role": "index" },
      { "name": "all", "role": "nobody" }
    ]
  }
}
JSON
unset SOLR_SEARCH_PASSWORD SOLR_INDEX_PASSWORD
# Without the log of requests: it would show who searches when.
export SOLR_LOG_LEVEL=WARN SOLR_REQUESTLOG_ENABLED=false LOG4J_PROPS=/opt/solr/server/resources/log4j2-console.xml
exec solr-foreground -Ddisable.configEdit=true
