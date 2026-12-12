package syslogs

import "testing"

func TestFilePage(t *testing.T) {
	files := make([]LogFile, filesPerPage+1)
	files[filesPerPage].Name = "last.log"
	for _, tc := range []struct{ count, request, page, pages, size int }{
		{0, 0, 0, 1, 0},
		{filesPerPage, 1, 0, 1, filesPerPage},
		{len(files), -1, 0, 2, filesPerPage},
		{len(files), 1, 1, 2, 1},
		{len(files), 99, 1, 2, 1},
	} {
		got := filePage(files[:tc.count], tc.request)
		rows := got["files"].([]LogFile)
		if got["page"] != tc.page || got["pages"] != tc.pages || len(rows) != tc.size || (tc.page == 1 && rows[0].Name != "last.log") {
			t.Errorf("count=%d request=%d: page=%v pages=%v rows=%d", tc.count, tc.request, got["page"], got["pages"], len(rows))
		}
	}
}
