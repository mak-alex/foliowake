// Package djvuandroid finds the DjVu decoder installed with the Android app.
package djvuandroid

// Decoder knows where Android installed the app's decoder executable.
//
//mygo:native
type Decoder interface {
	Program() (string, error)
}
