package llmclient

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsClientRejection(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"400", errors.New("error, status code: 400, status: 400 Bad Request"), true},
		{"401", errors.New("error, status code: 401, status: 401 Unauthorized"), true},
		{"422", errors.New("status code: 422"), true},
		{"500 不该算请求被拒", errors.New("status code: 500, status: 500 Internal Server Error"), false},
		{"502 不该算", errors.New("status code: 502"), false},
		{"429 是限流，可重试", errors.New("status code: 429, too many requests"), false},
		{"超时", errors.New("context deadline exceeded"), false},
		{"包装后的 400 也要认出来", fmt.Errorf("call model: %w", errors.New("status code: 400")), true},
	}
	for _, c := range cases {
		if got := IsClientRejection(c.err); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
