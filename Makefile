# Run "make" to see all targets.
SHELL := /bin/sh
# Versions: trivy 0.77.0, syft 1.58.0, gitleaks 8.30.1
TRIVY := aquasec/trivy@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36
SYFT := anchore/syft@sha256:1be4f32a53fdf0e20751603b88a26853044648089a017cc5cad7f5778a9fda03
GITLEAKS := zricethezav/gitleaks@sha256:c00b6bd0aeb3071cbcb79009cb16a60dd9e0a7c60e2be9ab65d25e6bc8abbb7f
HADOLINT := hadolint/hadolint@sha256:4bddb3dfc0f5183dfd32ddd0d63b4371a472b1845dd967aef63bc2cd7a89a480
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.11.0
OUT := .build
MONITORING := docker compose --env-file .env -f deployments/monitoring/compose.yaml --profile charts
IN_REPO := docker run --rm -v "$(CURDIR):/repo:ro" -w /repo
WITH_DOCKER := docker run --rm -v /var/run/docker.sock:/var/run/docker.sock

.PHONY: help dev storage tenants stop reset smoke contract e2e drill upgrade production-test rotation monitoring monitoring-stop test-monitoring load check install-web test test-api test-web test-scripts api-docs lint lint-api lint-web lint-files \
	vulnerabilities vulnerabilities-api vulnerabilities-web secrets scan-images licences sbom

help: ## Show this list
	@grep -hE '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F ':.*## ' '{printf "%-18s %s\n", $$1, $$2}'

dev: ## Build and start everything with the tenants dev and demo
	@! grep -qs '^DMS_DOMAIN=' .env || { echo "This is a real server: see docs/PRODUCTION.md."; exit 1; }
	@scripts/passwords.sh
	docker compose --profile images build
	scripts/start.sh
	scripts/files.sh add dev "Development" admin@dev.example
	scripts/files.sh add demo "Demo Company" admin@demo.example
	@echo "Mail with the links to set a password: http://mail.localhost:8080"

storage: ## Start the file storage of organizations ordered on the website for operators
	scripts/files.sh pending

tenants: ## List the tenants
	@docker compose run --rm tenantctl list

stop: monitoring-stop ## Stop everything, keep the data
	scripts/files.sh stop
	docker compose down

reset: ## Stop everything and delete all data, after a question
	@word=$$(sed -n 's/^DMS_DOMAIN=//p' .env 2>/dev/null); \
	printf 'This deletes all data. Type "%s" to continue: ' "$${word:-delete}"; read answer; [ "$$answer" = "$${word:-delete}" ]
	$(MONITORING) down --volumes
	scripts/files.sh delete
	docker compose down --volumes
	@[ ! -e .env ] || sed -i.old "/^DMS_AUDIT_OLD_KEYS=/d" .env; rm -f .env.old # they belong to the logs that are gone

contract: ## Test the running OpenCloud (tenants dev and demo), ClamAV, S3 and the reader against what the DMS expects
	@mkdir -p $(OUT)/contract-tests
	cd services/dms && CGO_ENABLED=0 go test -c -tags contract -o ../../$(OUT)/contract-tests/ ./internal/opencloud ./internal/clamav ./internal/staging ./internal/texts
	docker compose run --rm -T -v "$(CURDIR)/$(OUT)/contract-tests:/contract:ro" --entrypoint /contract/opencloud.test tenantctl -test.v -test.timeout 5m
	docker compose run --rm -T -v "$(CURDIR)/$(OUT)/contract-tests:/contract:ro" --entrypoint /contract/clamav.test worker -test.v -test.run Real -test.timeout 5m
	docker compose run --rm -T -v "$(CURDIR)/$(OUT)/contract-tests:/contract:ro" --entrypoint /contract/staging.test worker -test.v -test.timeout 1m
	docker compose run --rm -T -v "$(CURDIR)/$(OUT)/contract-tests:/contract:ro" -v "$(CURDIR)/services/dms/internal/texts/testdata:/testdata:ro" --entrypoint /contract/texts.test worker -test.v -test.run Real -test.timeout 5m

smoke: ## Test the running stack, including failures
	scripts/smoke.py

e2e: ## Test the pages of the running stack in a real browser; needs Chrome or CHROMIUM_PATH
	cd apps/web && pnpm exec playwright test --trace off

drill: ## Delete all development data, after a question, and restore it from a backup
	scripts/drill.py

upgrade: ## Delete all development data, after a question, and rehearse an update, going back, and another OpenCloud
	scripts/upgrade.py dms
	scripts/upgrade.py opencloud 9.1.1 9.1.2

production-test: ## Delete all development data, and rehearse a real server with HTTPS, an update and a restore; needs root
	scripts/production-test.py --yes

rotation: ## Change all passwords, keys and certificates of the running stack, and test that nothing breaks
	scripts/rotation.py

monitoring: ## Start charts about the running stack for operators
	@scripts/passwords.sh
	$(MONITORING) up --wait
	@echo "http://localhost:3300, user admin, password GRAFANA_ADMIN_PASSWORD in .env"

monitoring-stop: ## Stop the charts, keep their numbers
	$(MONITORING) down

test-monitoring: ## Test that the running programs give numbers for every chart
	scripts/monitoring.py

load: ## Measure how fast the pages are for 300 people at once; first scripts/load.py prepare
	scripts/load.py run
	scripts/load.py admin
	scripts/load.py uploads

check: lint test vulnerabilities secrets ## Everything that needs no running stack

install-web:
	cd apps/web && pnpm install --frozen-lockfile

test: test-api test-web test-scripts ## All tests

test-api: ## Go tests with race detector and a real PostgreSQL and Solr
	cd services/dms && ../../scripts/test-services.sh go test -race ./...

test-web: ## Type check and tests of the website
	cd apps/web && pnpm typecheck && pnpm test

test-scripts:
	cd scripts/licences && python3 -B test_check.py

api-docs: ## Write the lists in docs/API.md again after a change of the API
	cd services/dms && go test ./api/openapi -update

lint: lint-api lint-web lint-files ## All linters

lint-api:
	cd services/dms && golangci-lint run ./...

lint-web:
	cd apps/web && pnpm lint

lint-files:
	@scripts/passwords.sh
	docker compose config --quiet
	DMS_DOMAIN=dms.example DMS_SMTP_HOST=mail.example docker compose -f compose.yaml -f deployments/production/compose.yaml config --quiet
	docker compose --env-file .env -f deployments/backup/compose.yaml config --quiet
	docker compose --env-file .env -f deployments/monitoring/compose.yaml --profile charts config --quiet
	$(IN_REPO) $(HADOLINT) hadolint deployments/docker/dms.Dockerfile deployments/docker/web.Dockerfile deployments/docker/opencloud.Dockerfile deployments/docker/reader.Dockerfile

vulnerabilities: vulnerabilities-api vulnerabilities-web ## Known vulnerabilities in our dependencies

vulnerabilities-api:
	cd services/dms && go run $(GOVULNCHECK) ./...

vulnerabilities-web:
	cd apps/web && pnpm audit

secrets: ## Secrets in the Git history
	$(IN_REPO) $(GITLEAKS) git /repo --no-banner --redact

# The libraries inside OpenCloud are tracked privately (docs/SECURITY.md), so only
# its system packages are checked here.
scan-images: ## Known vulnerabilities in our images; needs built images
	@for image in dms:dev dms-backup:dev dms-web:dev dms-reader:dev "--pkg-types os dms-opencloud:9.1.2"; do \
	  $(WITH_DOCKER) -v dms-trivy:/root/.cache/trivy $(TRIVY_ARGS) $(TRIVY) image --scanners vuln \
	    --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 --no-progress $$image || exit 1; done

sbom: ## Lists of everything in our images, as CycloneDX in .build/sbom; needs built images
	@mkdir -p $(OUT)/sbom
	@for image in dms dms-backup dms-web dms-reader dms-opencloud; do \
	  tag=dev; [ $$image != dms-opencloud ] || tag=9.1.2; \
	  $(WITH_DOCKER) $(SYFT) scan docker:$$image:$$tag -q -o cyclonedx-json > $(OUT)/sbom/$$image.cdx.json || exit 1; \
	  echo "$(OUT)/sbom/$$image.cdx.json"; done

licences: ## Licences of everything we ship (ADR-012); needs built images
	@mkdir -p $(OUT)
	cd services/dms && go mod download
	$(WITH_DOCKER) -v "$$(cd services/dms && go env GOMODCACHE):/mod:ro" -e SYFT_GOLANG_LOCAL_MOD_CACHE_DIR=/mod \
	  -e SYFT_GOLANG_SEARCH_LOCAL_MOD_CACHE_LICENSES=true $(SYFT) scan docker:dms:dev -q -o syft-json > $(OUT)/dms.json
	cd apps/web && pnpm licenses list --json > ../../$(OUT)/web.json
	scripts/licences/check.py $(OUT)/licences.csv $(OUT)/dms.json $(OUT)/web.json
