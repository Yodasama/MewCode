package tool

type AccessMode string

const (
	AccessRead  AccessMode = "read"
	AccessWrite AccessMode = "write"
)

// AccessModeFor 返回内置工具的访问类别。未知工具按写类处理。
func AccessModeFor(name string) AccessMode {
	switch name {
	case SearchToolsName, "read_file", "glob", "grep":
		return AccessRead
	default:
		return AccessWrite
	}
}
