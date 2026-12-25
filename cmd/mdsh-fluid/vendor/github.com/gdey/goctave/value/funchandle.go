package value

// FuncHandle is a function handle value. It is immutable.
type FuncHandle struct {
	// Name is the function name for a simple handle (@sin); empty for an
	// anonymous function.
	Name string
	// Text is the display form, e.g. "@(x) x + 1" or "@sin".
	Text string
	// Impl is an opaque payload owned by the interpreter (closure, captured
	// variables, resolved function, ...).
	Impl any
}

// NewFuncHandle returns a handle to the named function, displayed as @name.
func NewFuncHandle(name string, impl any) *FuncHandle {
	return &FuncHandle{Name: name, Text: "@" + name, Impl: impl}
}

// NewAnonFunc returns an anonymous function handle with the given display
// text (e.g. "@(x) x + 1").
func NewAnonFunc(text string, impl any) *FuncHandle {
	return &FuncHandle{Text: text, Impl: impl}
}

// Class returns FuncHandleClass.
func (f *FuncHandle) Class() Class { return FuncHandleClass }

// Dims returns 1x1.
func (f *FuncHandle) Dims() []int { return []int{1, 1} }

// Numel returns 1.
func (f *FuncHandle) Numel() int { return 1 }

// IsEmpty returns false.
func (f *FuncHandle) IsEmpty() bool { return false }

// String returns the display text.
func (f *FuncHandle) String() string {
	if f.Text == "" && f.Name != "" {
		return "@" + f.Name
	}
	return f.Text
}

func (f *FuncHandle) markShared()    {}
func (f *FuncHandle) isShared() bool { return true }
