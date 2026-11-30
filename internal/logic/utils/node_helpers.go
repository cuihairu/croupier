package utils

import (
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/helper"
	"github.com/cuihairu/croupier/internal/model"
)

// ValidateNodeID ensures node ID is provided.
func ValidateNodeID(id string) (string, error) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return "", errorx.NewBadRequest("节点ID不能为空")
	}
	return trimmed, nil
}

// BuildNode converts model.Node to API Node type.
func BuildNode(node *model.Node) Node {
	// node.Resources is a datatypes.JSONMap (a named map type): even when its value is nil,
	// once placed in interface{} it carries type information, so `interface == nil` is always false -- the old
	// empty-value replacement branch never took effect and was removed; MarshalJSON of a nil JSONMap outputs
	// "null", and serialization behavior remains byte-for-byte identical to before the removal.
	return Node{
		Id:        node.NodeID,
		Name:      node.Name,
		Type:      node.Type,
		Status:    node.Status,
		IP:        node.IP,
		Port:      node.Port,
		Resources: node.Resources,
		UpdatedAt: helper.FormatTimestamp(node.UpdatedAt),
	}
}

// Local types for backward compatibility
type Node struct {
	Id        string      `json:"id"`
	Name      string      `json:"name"`
	Type      string      `json:"type"`
	Status    string      `json:"status"`
	IP        string      `json:"ip"`
	Port      int         `json:"port"`
	Resources interface{} `json:"resources"`
	UpdatedAt string      `json:"updatedAt"`
}
