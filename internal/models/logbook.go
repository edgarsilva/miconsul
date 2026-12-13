// Logbook saves the purpose of storing error/info/warn logs.
package models

import ()

type LogLevel string

const (
	LogLevelInfo  LogLevel = "info"
	LogLevelError LogLevel = "error"
	LogLevelWarn  LogLevel = "warn"
	LogLevelDebug LogLevel = "debug"
)

type Logbook struct {
	ID              uint
	UID             string
	Log             string
	Msg             string
	Data            string
	Level           LogLevel `form:"-"`
	LogbookableID   string
	LogbookableType string
	ModelBase
}
