module github.com/RubensCordeiro/rq

go 1.27

toolchain go1.27.5

require (
	github.com/RubensCordeiro/rq/rqkit v0.0.0
	github.com/klauspost/compress v1.20.5
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/crypto v0.52.0
	golang.org/x/term v0.43.0
)

require golang.org/x/sys v0.45.0 // indirect

replace github.com/RubensCordeiro/rq/rqkit => ./rqkit
