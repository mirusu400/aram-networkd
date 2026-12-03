//go:build !js || !wasm

package client

import "net/http"

func setRouteFetchPolicy(*http.Request) {}
