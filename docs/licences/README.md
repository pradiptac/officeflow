# Licence inventory

Scanned 2026-12-25. An engineering inventory, not legal advice.

## OpenCloud 9.1.2 (`opencloud-9.1.2.csv`)

| Part | Packages | Result |
|---|---|---|
| Go modules in the server | 325 | permissive, 6 with MPL-2.0 (unmodified); no GPL or AGPL |
| Login page (`idp`, not used by the DMS) | 96 npm | permissive |
| **Web UI** | itself **AGPL-3.0** | embedded in the official image, switched off by ADR-005 |
| npm packages listed by the web UI release | 558 | permissive, 3 MPL-2.0, 3 AGPL-3.0 (its own build settings) |
| Alpine packages in the image | 72 | separate programs, some GPL or LGPL |

Built from the pinned source without the web files, the server contains no AGPL part.
That build passes `poc/s3-storage` with the same results as the original.

## Planned components

| Component | Licence | Assessment |
|---|---|---|
| Keycloak, Solr | Apache-2.0 | fine |
| PostgreSQL | PostgreSQL Licence | fine |
| **Redis 8** | choice of RSALv2, SSPLv1 or AGPLv3 [1] | use **Valkey** (BSD-3-Clause) instead |
| Next.js, React | MIT | fine; image tool `sharp` brings LGPL `libvips`, fine unmodified |
| PaddleOCR | Apache-2.0 | fine; not used |
| Apache Tika 4.3, Tesseract 5 (ADR-027) | Apache-2.0 | fine; see below |
| **PyMuPDF** | AGPL-3.0 or commercial [2] | do not use; `pypdfium2` or `pypdf` instead |
| ClamAV | GPL-2.0 | fine as a separate service; do not link `libclamav` |
| Collabora Online | MPL-2.0 (vendor statement) | preferred for office editing; confirm support terms |
| ONLYOFFICE Community | AGPL-3.0, branding must stay [3] | needs a commercial licence for a closed product |

Solr, Tesseract, PostgreSQL and Collabora are from general knowledge or vendor
statements. Each is checked again with `scripts/licences/check.py` when it is added.
The other container images (Keycloak, PostgreSQL) were scanned, but about 200
Java packages in Keycloak declare no licence in their files; they are not resolved here.

**The reader** (`deployments/docker/reader.Dockerfile`) is the official image of Apache Tika plus Tesseract
from Ubuntu. It runs as a separate program and is not linked with the DMS. Scanned on 2026-12-25: 219 Ubuntu
packages, some GPL or LGPL, and 157 Java packages. Of these, most are Apache-2.0, MIT or BSD; Jetty is Apache-2.0 or
EPL-2.0, `jhighlight` CDDL or LGPL-2.1. `junrar` may be used and passed on, but not to build a RAR packer. `boilerpipe`, `parso`
and `isorelax` state no licence in their files; this must be resolved before the image is given to customers.

**Pages as pictures** (ADR-030): `go-pdfium` is MIT, `wazero` and `go-commons-pool` Apache-2.0, `golang.org/x/image` BSD-3-Clause.
`go-pdfium` brings PDFium as a WebAssembly file, which `make licences` does not see. PDFium is BSD-3-Clause and
Apache-2.0, with parts under other permissive licences (FreeType, libjpeg-turbo, OpenJPEG, Little CMS, zlib and more); from
general knowledge. Their texts must go with the image that is given to customers.

**Design of the website** (ADR-040): the styles of shadcn/ui and ReUI are MIT; their texts are in
`apps/web/src/components/ui/LICENCES.md`. Tailwind CSS is MIT, the icons of Lucide are ISC, the font Geist is OFL-1.1. React Bits is MIT with the
Commons Clause, so nothing of it is in this repository.

[1] https://redis.io/legal/licenses/  [2] PyPI metadata of PyMuPDF
[3] https://helpcenter.onlyoffice.com/docs/faq/docs-community.aspx

## Repeat the scan

```bash
syft scan opencloudeu/opencloud:9.1.2 -o syft-json=opencloud-image.json
```

```bash
scripts/licences/check.py inventory.csv opencloud-image.json web.csv idp.json
```

Set `SYFT_GOLANG_SEARCH_LOCAL_VENDOR_LICENSES=true` and `SYFT_GOLANG_LOCAL_VENDOR_DIR`
to the `vendor` directory of the pinned source. `web.csv` comes from the
`third-party-licenses.tar.gz` of the web release, `idp.json` from
`pnpm licenses list --prod --json` in `services/idp`.
With the web UI included the check fails on purpose (exit 1).
