package store

import (
	"context"
	"fmt"
	"testing"
)

func TestListJobDashboardAndHistoryPagination(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	h1, err := st.CreateHost(ctx, Host{Name: "h1", Addr: "127.0.0.1", Port: 22, Username: "root", AuthType: "password", PasswordEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	h2, err := st.CreateHost(ctx, Host{Name: "h2", Addr: "127.0.0.2", Port: 22, Username: "root", AuthType: "password", PasswordEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}

	// 2 old running jobs + 105 terminal jobs across 2 hosts.
	if err := st.CreateJob(ctx, Job{ID: "run-1", HostID: h1.ID, Command: "sleep 99", Cwd: "~", Status: "running", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateJob(ctx, Job{ID: "run-2", HostID: h2.ID, Command: "sleep 88", Cwd: "~", Status: "running", StartedAt: 2}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 105; i++ {
		hostID := h1.ID
		if i%5 == 0 {
			hostID = h2.ID
		}
		if err := st.CreateJob(ctx, Job{
			ID:        fmt.Sprintf("done-%03d", i),
			HostID:    hostID,
			Command:   "echo ok",
			Cwd:       "~",
			Status:    "exited",
			StartedAt: int64(100 + i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	dash, err := st.ListJobDashboard(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 2 running + 100 newest terminal = 102
	if len(dash) != 102 {
		t.Fatalf("首页任务数 = %d, 期望 102", len(dash))
	}
	if dash[0].ID != "done-105" || dash[99].ID != "done-006" || dash[100].ID != "run-2" || dash[101].ID != "run-1" {
		t.Fatalf("首页排序或截断异常: first=%s 100th=%s last2=%s,%s", dash[0].ID, dash[99].ID, dash[100].ID, dash[101].ID)
	}

	page2, next, err := st.ListJobHistory(ctx, nil, &JobCursor{StartedAt: dash[99].StartedAt, ID: dash[99].ID}, JobHistoryPageSize)
	if err != nil {
		t.Fatal(err)
	}
	if next != nil {
		t.Fatalf("末页不应返回 next cursor: %#v", next)
	}
	if len(page2) != 5 || page2[0].ID != "done-005" || page2[4].ID != "done-001" {
		t.Fatalf("第二页结果异常: len=%d", len(page2))
	}

	// Host filter only sees h2 jobs (1 running + 21 terminal = 22).
	h2Dash, err := st.ListJobDashboard(ctx, &h2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(h2Dash) != 22 {
		t.Fatalf("按主机过滤任务数 = %d, 期望 22", len(h2Dash))
	}
}

func TestListJobsPageDuringCompletion(t *testing.T) {
	ctx := t.Context()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// 所有任务都能放入一页，状态变更期间每个 ID 也必须恰好出现一次。
	const count = 50
	for i := range count {
		job := Job{ID: fmt.Sprintf("job-%02d", i), HostID: 1, Command: "example", Cwd: "/", Status: "running", StartedAt: 100}
		if err := st.CreateJob(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		for i := range count {
			if err := st.UpdateJobState(ctx, fmt.Sprintf("job-%02d", i), "exited", nil); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	defer func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	for range count {
		page, next, err := st.ListJobsPage(ctx, nil, nil, nil, count)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) != count || next != nil {
			t.Fatalf("任务数 %d，期望 %d，下一页 %v", len(page), count, next)
		}
		for i, job := range page {
			if want := fmt.Sprintf("job-%02d", count-1-i); job.ID != want {
				t.Fatalf("第 %d 条任务 %s，期望 %s", i, job.ID, want)
			}
		}
	}
}
