package cleanup

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRecycleFailureOutcome(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		isDir bool
		want  []string
	}{
		{
			name: "not-supported-directory", err: windows.ERROR_NOT_SUPPORTED, isDir: true,
			want: []string{"回收站不支持删除该目录", "ERROR_NOT_SUPPORTED", "未做永久删除", "管理员", "永久删除模式"},
		},
		{
			name: "not-supported-file", err: windows.ERROR_NOT_SUPPORTED, isDir: false,
			want: []string{"不支持回收站删除", "未删除文件", "管理员"},
		},
		{
			name: "access-denied", err: windows.ERROR_ACCESS_DENIED, isDir: true,
			want: []string{"管理员", "手动清理"},
		},
		{
			name: "generic", err: errors.New("disk full"), isDir: false,
			want: []string{"回收站删除失败", "disk full"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := recycleFailureOutcome(tc.err, tc.isDir)
			if out.Success || out.Status != "failed" {
				t.Fatalf("unexpected outcome: %+v", out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.Message, want) {
					t.Errorf("message %q missing %q", out.Message, want)
				}
			}
		})
	}
}
