# Reads the text of files (ADR-027): Apache Tika, and Tesseract for scanned pages. The
# complete image of the Tika project is not used: it also installs programs we do not
# need and fonts with a licence of their own.
FROM apache/tika:4.3.0-1@sha256:12c38d08541b5cfc5b2da7c1da8f561444fefed96a34ced42d3241c98f073864
USER root
# The languages are those in services/dms/internal/texts/languages.go; a contract test compares
# them. Always the newest packages with their security fixes, so their versions are not pinned.
# Pebble is a program of the base image that nothing here uses.
# hadolint ignore=DL3008,SC2086
RUN set -e; apt-get update -q; DEBIAN_FRONTEND=noninteractive apt-get upgrade -qy; \
    packages=tesseract-ocr; \
    for l in ara ben bul cat ces chi-sim chi-tra dan deu ell eng est fas fin fra guj heb hin hrv hun ind isl ita \
             jpn kan kor lav lit mal mar msa nld nor pan pol por ron rus slk slv spa srp swe tam tel tha tur ukr urd vie; do \
      packages="$packages tesseract-ocr-$l"; done; \
    DEBIAN_FRONTEND=noninteractive apt-get install -qy --no-install-recommends $packages; \
    rm -f /usr/bin/pebble; \
    rm -rf /var/lib/apt/lists/* /var/cache/apt/* /var/log/*
COPY config.json /etc/reader/config.json
USER 35002:35002
# One processor per page; several files are read at the same time instead.
ENV OMP_THREAD_LIMIT=1
ENTRYPOINT ["java", "-Xmx512m", "-Djava.io.tmpdir=/tmp", "-Dtika.plugins.extraRoots=/tika-plugins", \
  "-cp", "/opt/tika-server/*:/opt/tika-server/lib/*", "org.apache.tika.server.core.TikaServerCli", \
  "-h", "127.0.0.1", "-c", "/etc/reader/config.json"]
