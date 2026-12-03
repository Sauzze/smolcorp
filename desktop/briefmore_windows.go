package desktop

import "os"

// noFollow is nothing on Windows, whose links need a privilege to make: the
// file is checked to be a plain one just before it's opened.
const noFollow = 0

// noWait is nothing on Windows: a file's done line is opened only once it's checked to be a plain file.
const noWait = 0

// oneLink is always true on Windows, where a done line's file is checked to be a plain one just before it's opened.
func oneLink(os.FileInfo) bool { return true }

// fileKey is nothing on Windows, whose Stat holds no file index: a list is read again when its size or time changes.
func fileKey(os.FileInfo) string { return "" }
