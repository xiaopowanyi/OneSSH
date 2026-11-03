package store

import (
	"context"
	"strings"
	"testing"
)

func TestMetricDisksCompressionRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	h, err := st.CreateHost(ctx, Host{Name: "m-host", Addr: "127.0.0.1", Port: 22, Username: "root", AuthType: "password", PasswordEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}

	// Small payload stays plain text because gzip header would be larger.
	small := `[{"mount":"/","used":1}]`
	if err := st.AddMetric(ctx, Metric{HostID: h.ID, Ts: 1000, DisksJSON: small}); err != nil {
		t.Fatal(err)
	}

	// Large repetitive JSON triggers gzip BLOB storage.
	large := `[{"mount":"` + strings.Repeat("/var/lib/containerd/overlay2", 20) + `","used":12345}]`
	if err := st.AddMetric(ctx, Metric{HostID: h.ID, Ts: 2000, DisksJSON: large}); err != nil {
		t.Fatal(err)
	}

	var storedSmall, storedLarge string
	if err := st.DB.QueryRowContext(ctx, `SELECT disks_json FROM metrics WHERE host_id=? AND ts=1000`, h.ID).Scan(&storedSmall); err != nil {
		t.Fatal(err)
	}
	if storedSmall != small {
		t.Fatalf("小指标不应压缩，实际 = %q", storedSmall)
	}
	if err := st.DB.QueryRowContext(ctx, `SELECT disks_json FROM metrics WHERE host_id=? AND ts=2000`, h.ID).Scan(&storedLarge); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(storedLarge, metricDisksGZIPPrefix) {
		t.Fatalf("大指标应写入 gzip 前缀")
	}

	latest, err := st.LatestMetric(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if latest.DisksJSON != large {
		t.Fatalf("LatestMetric 解压不一致: got len=%d want len=%d", len(latest.DisksJSON), len(large))
	}

	since, err := st.MetricsSince(ctx, h.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(since) != 2 || since[0].DisksJSON != small || since[1].DisksJSON != large {
		t.Fatalf("MetricsSince 返回异常: %#v", since)
	}
}

func TestCompactMetricStorageResumesAndMarksDone(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	h, err := st.CreateHost(ctx, Host{Name: "legacy-host", Addr: "127.0.0.1", Port: 22, Username: "root", AuthType: "password", PasswordEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}

	large := `[{"mount":"` + strings.Repeat("/mnt/volume/", 25) + `","total":999999}]`
	for i := int64(1); i <= 5; i++ {
		if _, err := st.DB.ExecContext(ctx, `INSERT INTO metrics(host_id,ts,disks_json) VALUES(?,?,?)`, h.ID, i*1000, large); err != nil {
			t.Fatal(err)
		}
	}

	if err := st.CompactMetricStorage(ctx); err != nil {
		t.Fatal(err)
	}

	var compDone, compactDone int
	if err := st.DB.QueryRowContext(ctx, `SELECT compression_done,compaction_done FROM metric_disk_storage_state WHERE id=1`).Scan(&compDone, &compactDone); err != nil {
		t.Fatal(err)
	}
	if compDone != 1 || compactDone != 1 {
		t.Fatalf("压缩状态未标记完成: compression_done=%d compaction_done=%d", compDone, compactDone)
	}

	rows, err := st.MetricsSince(ctx, h.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("记录数 = %d, 期望 5", len(rows))
	}
	for i, row := range rows {
		if row.DisksJSON != large {
			t.Fatalf("第 %d 条解压内容不一致", i)
		}
		var raw string
		if err := st.DB.QueryRowContext(ctx, `SELECT disks_json FROM metrics WHERE host_id=? AND ts=?`, h.ID, row.Ts).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(raw, metricDisksGZIPPrefix) {
			t.Fatalf("第 %d 条未就地压缩", i)
		}
	}
}

func TestCleanupAuditRemovesExpiredEntries(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for _, ts := range []int64{100, 200, 5000} {
		if err := st.AddAudit(ctx, Audit{Ts: ts, Tool: "exec", ParamsJSON: "{}", OK: true, Outcome: AuditOutcomeOK}); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := st.CleanupAudit(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("删除行数 = %d, 期望 2", removed)
	}
	left, err := st.ListAudit(ctx, nil, nil, nil, nil, "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Ts != 5000 {
		t.Fatalf("剩余审计 = %#v", left)
	}
}
