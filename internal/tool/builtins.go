package tool

func RegisterBuiltins(registry *Registry, workspace *Workspace) error {
	if registry == nil {
		return newToolError("", ErrInvalidInput, "Registry 不能为空", nil)
	}
	if workspace == nil {
		return newToolError("", ErrInvalidInput, "Workspace 不能为空", nil)
	}
	tools := []Tool{
		NewReadFile(workspace),
		NewGlob(workspace),
		NewGrep(workspace),
		NewWriteFile(workspace),
		NewEditFile(workspace),
		NewBash(workspace),
	}
	for _, t := range tools {
		if err := registry.Register(t); err != nil {
			return err
		}
	}
	return nil
}
