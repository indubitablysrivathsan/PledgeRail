package shared

import (
	"context"
	"errors"
	"net/http"
)

type AppError struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *AppError) Error() string { return e.Message }

func Err(status int, code, msg string) *AppError { return &AppError{status, code, msg} }
func BadRequest(msg string) *AppError            { return Err(http.StatusBadRequest, "BAD_REQUEST", msg) }
func NotFound(msg string) *AppError              { return Err(http.StatusNotFound, "NOT_FOUND", msg) }
func Forbidden(msg string) *AppError             { return Err(http.StatusForbidden, "FORBIDDEN", msg) }
func Unauthorized(msg string) *AppError          { return Err(http.StatusUnauthorized, "UNAUTHORIZED", msg) }
func Conflict(msg string) *AppError              { return Err(http.StatusConflict, "CONFLICT", msg) }
func Unprocessable(msg string) *AppError {
	return Err(http.StatusUnprocessableEntity, "UNPROCESSABLE", msg)
}

func AsAppError(err error) *AppError {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae
	}
	return Err(http.StatusInternalServerError, "INTERNAL", "internal error")
}

type actorKey struct{}

func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}
func ActorFrom(ctx context.Context) Actor {
	a, _ := ctx.Value(actorKey{}).(Actor)
	return a
}
