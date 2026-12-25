package docs

import _ "embed"

// OpenAPISpec contains the canonical OpenAPI YAML specification.
//
//go:embed openapi.yaml
var OpenAPISpec []byte
