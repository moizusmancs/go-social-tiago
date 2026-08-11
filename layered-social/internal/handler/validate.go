// Package handler holds the thin HTTP adapters: decode a request,
// call exactly one service method, translate the result into a response.
// No handler contains a business rule — if you find yourself writing an
// if-statement that isn't about HTTP, it belongs in a service instead.
package handler

import "github.com/go-playground/validator/v10"

var validate = validator.New(validator.WithRequiredStructEnabled())
