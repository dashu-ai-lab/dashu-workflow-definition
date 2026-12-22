package domain

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Canonical 使数据库 JSONB 的键顺序和数字表示不会改变跨服务摘要。
func Canonical(raw []byte) (json.RawMessage, error) {
	var v any
	if err := Decode(raw, &v); err != nil {
		return nil, err
	}
	normalized, err := normalize(v)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(normalized)
	if err != nil || len(encoded) > 1<<20 {
		return nil, ErrInput
	}
	return encoded, nil
}

// normalize 按值规范化全部嵌套数字，且不将整数转换成浮点数。
func normalize(v any) (any, error) {
	switch value := v.(type) {
	case json.Number:
		return decimal(value)
	case []any:
		for i, el := range value {
			n, err := normalize(el)
			if err != nil {
				return nil, err
			}
			value[i] = n
		}
	case map[string]any:
		for k, el := range value {
			n, err := normalize(el)
			if err != nil {
				return nil, err
			}
			value[k] = n
		}
	}
	return v, nil
}

// decimal 用有限十进制表达精确值；拒绝超范围指数，避免小请求放大。
func decimal(n json.Number) (json.Number, error) {
	s := n.String()
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign = "-"
		s = s[1:]
	}
	exp := 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		x, err := strconv.Atoi(s[i+1:])
		if err != nil || x < -128 || x > 128 {
			return "", ErrInput
		}
		exp = x
		s = s[:i]
	}
	before, after, _ := strings.Cut(s, ".")
	digits := before + after
	if len(digits) > 384 {
		return "", ErrInput
	}
	trim := strings.TrimLeft(digits, "0")
	if trim == "" {
		return "0", nil
	}
	point := len(before) + exp - (len(digits) - len(trim))
	trim = strings.TrimRight(trim, "0")
	// 展开后的总位数还要符合输入上限，确保 JSONB 读回可以再次规范化。
	if max(point, len(trim)+max(0, 1-point)) > 384 {
		return "", ErrInput
	}
	switch {
	case point <= 0:
		return json.Number(sign + "0." + strings.Repeat("0", -point) + trim), nil
	case point >= len(trim):
		return json.Number(sign + trim + strings.Repeat("0", point-len(trim))), nil
	default:
		return json.Number(sign + trim[:point] + "." + trim[point:]), nil
	}
}
