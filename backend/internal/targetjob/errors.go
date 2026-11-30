package targetjob

import "errors"

var (
	ErrNotFound   = errors.New("target job not found")
	ErrValidation = errors.New("target job validation failed")
	ErrConflict   = errors.New("target job was updated by another request")
)
