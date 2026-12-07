package logger

import (
	"io"
	"log/slog"
)

func New(output io.Writer) *slog.Logger {
	return NewWithLevel(output, slog.LevelInfo)
}

func NewWithLevel(output io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(output, &slog.HandlerOptions{Level: level}))
}
