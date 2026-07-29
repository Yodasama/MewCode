package permission

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

func appendRule(path string, rule Rule) error {
	if path == "" {
		return fmt.Errorf("权限配置路径为空")
	}
	var document yaml.Node
	mode := fs.FileMode(0o600)
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if info, statErr := os.Stat(path); statErr == nil {
			mode = info.Mode().Perm()
		}
		if err := yaml.Unmarshal(data, &document); err != nil {
			return fmt.Errorf("解析权限配置 %q 失败: %w", path, err)
		}
	case errors.Is(err, fs.ErrNotExist):
		document = newConfigDocument()
	default:
		return fmt.Errorf("读取权限配置 %q 失败: %w", path, err)
	}

	root, err := mappingRoot(&document)
	if err != nil {
		return fmt.Errorf("权限配置 %q: %w", path, err)
	}
	permissions := mappingValue(root, "permissions")
	if permissions == nil {
		permissions = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendMapping(root, "permissions", permissions)
	} else if permissions.Kind != yaml.MappingNode {
		return fmt.Errorf("权限配置 %q 的 permissions 必须是 mapping", path)
	}
	rules := mappingValue(permissions, "rules")
	if rules == nil {
		rules = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		appendMapping(permissions, "rules", rules)
	} else if rules.Kind != yaml.SequenceNode {
		return fmt.Errorf("权限配置 %q 的 permissions.rules 必须是 sequence", path)
	}
	for _, node := range rules.Content {
		var existing Rule
		if err := node.Decode(&existing); err == nil && existing == rule {
			return nil
		}
	}
	var ruleNode yaml.Node
	if err := ruleNode.Encode(rule); err != nil {
		return fmt.Errorf("编码权限规则失败: %w", err)
	}
	rules.Content = append([]*yaml.Node{&ruleNode}, rules.Content...)

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("创建权限配置目录失败: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".mewcode-permissions-*")
	if err != nil {
		return fmt.Errorf("创建权限配置临时文件失败: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return fmt.Errorf("设置权限配置权限失败: %w", err)
	}
	encoder := yaml.NewEncoder(temp)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		encoder.Close()
		temp.Close()
		return fmt.Errorf("写入权限配置失败: %w", err)
	}
	if err := encoder.Close(); err != nil {
		temp.Close()
		return fmt.Errorf("关闭权限配置编码器失败: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("同步权限配置失败: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("关闭权限配置失败: %w", err)
	}
	if err := os.Rename(tempName, path); err != nil {
		return fmt.Errorf("原子替换权限配置失败: %w", err)
	}
	return nil
}

func newConfigDocument() yaml.Node {
	root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	return yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}
}

func mappingRoot(document *yaml.Node) (*yaml.Node, error) {
	if document.Kind != yaml.DocumentNode || len(document.Content) != 1 ||
		document.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("顶层必须是 mapping")
	}
	return document.Content[0], nil
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1]
		}
	}
	return nil
}

func appendMapping(mapping *yaml.Node, key string, value *yaml.Node) {
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		value,
	)
}
