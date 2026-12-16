package access

// Row is one operation's declaration: the right it needs and the object it acts on.
type Row struct {
	Operation string
	Right     string
	Object    string
	Also      string
}
