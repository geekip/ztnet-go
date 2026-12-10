// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Match the upstream SuperJSON 1.x serializer, including Prisma DateTime/BigInt
// values. JSON is normalized first so named controller map types work as well.
func superJSON(value any) Object {
	encoded, err := json.Marshal(value)
	if err != nil {
		return Object{"json": nil}
	}
	var normalized any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if decoder.Decode(&normalized) != nil {
		return Object{"json": nil}
	}
	annotations := Object{}
	var visit func(any, string, string) any
	visit = func(v any, path, key string) any {
		switch node := v.(type) {
		case map[string]any:
			for k, item := range node {
				part := strings.ReplaceAll(strings.ReplaceAll(k, "\\", "\\\\"), ".", "\\.")
				if path != "" {
					part = path + "." + part
				}
				node[k] = visit(item, part, k)
			}
		case []any:
			for i, item := range node {
				part := strconv.Itoa(i)
				if path != "" {
					part = path + "." + part
				}
				node[i] = visit(item, part, "")
			}
		case string:
			switch key {
			case "createdAt", "updatedAt", "expiresAt", "lastLogin", "lastseen", "lastActive", "joinedAt", "readAt", "deletedAt", "timestamp":
				if date, e := time.Parse(time.RFC3339Nano, node); e == nil {
					annotations[path] = []string{"Date"}
					return date.UTC().Format("2006-01-02T15:04:05.000Z")
				}
			}
		}
		if (key == "plID" || key == "plBirth") && v != nil {
			annotations[path] = []string{"bigint"}
			return Str(v)
		}
		return v
	}
	normalized = visit(normalized, "", "")
	result := Object{"json": normalized}
	if len(annotations) > 0 {
		result["meta"] = Object{"values": annotations}
	}
	return result
}
