package tlsutil

import "os"

func readFile(p string) ([]byte, error)      { return os.ReadFile(p) }
func statFile(p string) (os.FileInfo, error) { return os.Stat(p) }
