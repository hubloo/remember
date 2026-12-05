package claudecode

import (
	"bytes"
	"encoding/json"
)

// The lines of a transcript are read by their bytes. A line is an object whose few fields of its
// own say what it is, next to a message that may hold megabytes: the message is passed over by
// looking for the ends of its strings alone, and only what a turn needs of it is decoded.

// members calls visit with each key of the object data writes, without its quotes, and its value
// as written; false for data that is not an object. The keys Remember reads hold no escape, so
// they are compared as written.
func members(data []byte, visit func(key, value []byte)) bool {
	i := space(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = space(data, i+1)
	if i < len(data) && data[i] == '}' {
		return true
	}
	for i < len(data) && data[i] == '"' {
		end := stringEnd(data, i)
		if end < 0 {
			return false
		}
		key := data[i+1 : end-1]
		i = space(data, end)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = space(data, i+1)
		end = valueEnd(data, i)
		if end < 0 {
			return false
		}
		visit(key, data[i:end])
		i = space(data, end)
		switch {
		case i < len(data) && data[i] == '}':
			return true
		case i < len(data) && data[i] == ',':
			i = space(data, i+1)
		default:
			return false
		}
	}
	return false
}

func space(data []byte, i int) int {
	for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\n' || data[i] == '\r') {
		i++
	}
	return i
}

// stringEnd returns where the string that opens at data[i] ends, past its closing quote; -1 when
// it is not closed.
func stringEnd(data []byte, i int) int {
	for j := i + 1; ; j++ {
		k := bytes.IndexByte(data[j:], '"')
		if k < 0 {
			return -1
		}
		j += k
		escapes := 0
		for b := j - 1; data[b] == '\\'; b-- {
			escapes++
		}
		if escapes%2 == 0 {
			return j + 1
		}
	}
}

// valueEnd returns where the value that starts at data[i] ends; -1 when it does not.
func valueEnd(data []byte, i int) int {
	if i >= len(data) {
		return -1
	}
	switch data[i] {
	case '"':
		return stringEnd(data, i)
	case '{', '[':
		depth := 0
		for j := i; j < len(data); j++ {
			switch data[j] {
			case '"':
				end := stringEnd(data, j)
				if end < 0 {
					return -1
				}
				j = end - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1
				}
			}
		}
		return -1
	default:
		j := i
		for j < len(data) && !bytes.ContainsRune([]byte(",}] \t\n\r"), rune(data[j])) {
			j++
		}
		if j == i {
			return -1
		}
		return j
	}
}

// stringOf returns the string a value writes; empty for a value that is not a string.
func stringOf(value []byte) string {
	if len(value) < 2 || value[0] != '"' {
		return ""
	}
	if bytes.IndexByte(value, '\\') < 0 {
		return string(value[1 : len(value)-1])
	}
	var s string
	if json.Unmarshal(value, &s) != nil {
		return ""
	}
	return s
}

// field returns the value of a key of an object, as written; nil when the object has none.
func field(object []byte, key string) []byte {
	var found []byte
	members(object, func(k, value []byte) {
		if string(k) == key {
			found = value
		}
	})
	return found
}
