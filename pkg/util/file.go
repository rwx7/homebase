package util

import "os"

// Exists check if path exists
// The three path predicates homebase uses. They are stat-based, so a symlink is
// judged by its target: a link to a file is a file, and a dangling link is nothing
// at all. See predicates_test.go for the table.
//
// ExistsFile means "exists and is not a directory", not "is a regular file": no
// caller needs to tell a socket or a device apart from a file, and every call site
// is a "can I read or replace this?" question. Keeping one spelling of each is the
// point -- file.go and link.go used to carry two sets that agreed only by accident.

// Exists reports whether path resolves to anything at all.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// ExistsFile reports whether path resolves to something that is not a directory.
func ExistsFile(path string) bool {
	stat, err := os.Stat(path)
	return err == nil && !stat.IsDir()
}

// ExistsDir reports whether path resolves to a directory.
func ExistsDir(path string) bool {
	stat, err := os.Stat(path)
	return err == nil && stat.IsDir()
}
