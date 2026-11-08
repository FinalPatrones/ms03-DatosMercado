# Calidad de ms03 en local. Lo mismo corre en GitHub Actions en los PR hacia main
# (.github/workflows/calidad.yml). Requiere Go 1.25 o superior.
#   make calidad       go build + go vet + staticcheck + golangci-lint + pruebas (cobertura >= 80 %)
#   make integracion   levanta ms03 con el proveedor falso y caché en memoria y corre la colección Postman
#   make local         levanta ms03 en local con el proveedor falso
# Con MONGO_URL_PRUEBAS=mongodb://localhost:27017 las pruebas también cubren el almacén
# de series en MongoDB (db03); sin ella esas pruebas se saltan.

STATICCHECK   ?= honnef.co/go/tools/cmd/staticcheck@v0.7.0
GOLANGCI_LINT ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.0
COBERTURA_MIN ?= 80
PUERTO        ?= 8113

.PHONY: calidad build vet staticcheck lint pruebas integracion local

calidad: build vet staticcheck lint pruebas

build:
	go build ./...

vet:
	go vet ./...

staticcheck:
	go run $(STATICCHECK) ./...

lint:
	go run $(GOLANGCI_LINT) run ./...

pruebas:
	go test -coverpkg=./... -coverprofile=cobertura.out ./...
	@go tool cover -func=cobertura.out | awk -v min=$(COBERTURA_MIN) \
		'/^total:/ { sub("%", "", $$3); printf "Cobertura total: %s %% (mínimo %s %%)\n", $$3, min; if ($$3+0 < min) exit 1 }'

local:
	PROVEEDOR_COTIZACIONES=falso PUERTO=$(PUERTO) go run ./cmd/servidor

integracion:
	@go build -o bin/servidor ./cmd/servidor
	@PROVEEDOR_COTIZACIONES=falso PUERTO=$(PUERTO) GIN_MODE=release ./bin/servidor > bin/servidor.log 2>&1 & \
	pid=$$!; trap 'kill $$pid' EXIT; \
	for i in $$(seq 1 30); do curl -fsS http://localhost:$(PUERTO)/salud > /dev/null 2>&1 && break; sleep 0.5; done; \
	npx -y newman run postman/ms03-datos-mercado.postman_collection.json -e postman/local.postman_environment.json \
		--env-var baseUrl=http://localhost:$(PUERTO)
