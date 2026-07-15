package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const version = "0.4.0-recovery"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		printUsage()
		return errors.New("サブコマンドを指定してください（安全な初回実行は audit）")
	}

	switch args[0] {
	case "audit":
		cfg, err := parseAuditFlags(args[1:])
		if err != nil {
			return err
		}
		return RunAudit(ctx, cfg)
	case "safety-backup":
		cfg, err := parseSafetyBackupFlags(args[1:])
		if err != nil {
			return err
		}
		return RunSafetyBackup(ctx, cfg)
	case "stage-restore":
		cfg, err := parseStageRestoreFlags(args[1:])
		if err != nil {
			return err
		}
		return RunStageRestore(ctx, cfg)
	case "stage-restore-batch":
		cfg, err := parseStageRestoreBatchFlags(args[1:])
		if err != nil {
			return err
		}
		return RunStageRestoreBatch(ctx, cfg)
	case "stage-verify":
		cfg, err := parseStageVerifyFlags(args[1:])
		if err != nil {
			return err
		}
		return RunStageVerify(ctx, cfg)
	case "replace-staged":
		cfg, err := parseReplaceStagedFlags(args[1:])
		if err != nil {
			return err
		}
		return RunReplaceStaged(ctx, cfg)
	case "recovery-plan":
		cfg, err := parseRecoveryPlanFlags(args[1:])
		if err != nil {
			return err
		}
		return RunRecoveryPlan(ctx, cfg)
	case "probe-downloads":
		cfg, err := parseDownloadProbeFlags(args[1:])
		if err != nil {
			return err
		}
		return RunDownloadProbes(ctx, cfg)
	case "salvage-verify":
		cfg, err := parseSalvageVerifyFlags(args[1:])
		if err != nil {
			return err
		}
		return RunSalvageVerify(ctx, cfg)
	case "salvage-tag-copies":
		cfg, err := parseSalvageTagFlags(args[1:])
		if err != nil {
			return err
		}
		return RunSalvageTagCopies(ctx, cfg)
	case "salvage-export-artwork":
		cfg, err := parseSalvageArtworkFlags(args[1:])
		if err != nil {
			return err
		}
		return RunSalvageArtworkExport(ctx, cfg)
	case "salvage-restore-plan":
		cfg, err := parseSalvageRestorePlanFlags(args[1:])
		if err != nil {
			return err
		}
		return RunSalvageRestorePlan(ctx, cfg)
	case "salvage-cutover-preflight":
		cfg, err := parseSalvageCutoverPreflightFlags(args[1:])
		if err != nil {
			return err
		}
		return RunSalvageCutoverPreflight(ctx, cfg)
	case "salvage-restore-metadata":
		cfg, err := parseSalvageMetadataRestoreFlags(args[1:])
		if err != nil {
			return err
		}
		return RunSalvageMetadataRestore(ctx, cfg)
	case "snapshot-target":
		cfg, err := parseTargetSnapshotFlags(args[1:])
		if err != nil {
			return err
		}
		return RunTargetSnapshot(ctx, cfg)
	case "snapshot-target-batch":
		cfg, err := parseTargetSnapshotBatchFlags(args[1:])
		if err != nil {
			return err
		}
		return RunTargetSnapshotBatch(ctx, cfg)
	case "verify-snapshot-playlists":
		cfg, err := parseVerifySnapshotPlaylistsFlags(args[1:])
		if err != nil {
			return err
		}
		return RunVerifySnapshotPlaylists(ctx, cfg)
	case "delete-snapshotted":
		cfg, err := parseDeleteSnapshottedFlags(args[1:])
		if err != nil {
			return err
		}
		return RunDeleteSnapshotted(ctx, cfg)
	case "restore-playlist-shadow":
		cfg, err := parseRestorePlaylistShadowFlags(args[1:])
		if err != nil {
			return err
		}
		return RunRestorePlaylistShadow(ctx, cfg)
	case "delete-snapshotted-batch":
		cfg, err := parseDeleteSnapshottedBatchFlags(args[1:])
		if err != nil {
			return err
		}
		return RunDeleteSnapshottedBatch(ctx, cfg)
	case "delete-resurrected-cloud-batch":
		cfg, err := parseDeleteResurrectedCloudFlags(args[1:])
		if err != nil {
			return err
		}
		return RunDeleteResurrectedCloud(ctx, cfg)
	case "restore-playlist-batch":
		cfg, err := parseRestorePlaylistBatchFlags(args[1:])
		if err != nil {
			return err
		}
		return RunRestorePlaylistBatch(ctx, cfg)
	case "version", "--version", "-version":
		fmt.Printf("itunes-sync %s\n", version)
		return nil
	case "help", "--help", "-h":
		printUsage()
		return nil
	case "apply", "restore", "delete":
		return errors.New("破壊操作は監査結果の承認前には利用できません。このビルドは読み取り専用です")
	default:
		printUsage()
		return fmt.Errorf("未知のサブコマンド: %s", args[0])
	}
}

func parseDeleteResurrectedCloudFlags(args []string) (DeleteResurrectedCloudConfig, error) {
	fs := flag.NewFlagSet("delete-resurrected-cloud-batch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := DeleteResurrectedCloudConfig{}
	fs.StringVar(&cfg.SnapshotManifest, "snapshot-manifest", "", "削除前スナップショットmanifest.json（必須）")
	fs.StringVar(&cfg.StageResultJSON, "stage-result", "", "163曲完了済みstage-batch-result.json（必須）")
	fs.StringVar(&cfg.MetadataResultJSON, "metadata-result", "", "163曲完了済みmetadata-restore-result.json（必須）")
	fs.StringVar(&cfg.OutputDir, "output", "", "再出現旧参照の計画・結果出力先（必須）")
	fs.BoolVar(&cfg.Execute, "execute", false, "プレイリスト非所属で再出現した旧uploaded shared trackだけを削除する")
	if err := fs.Parse(args); err != nil {
		return DeleteResurrectedCloudConfig{}, err
	}
	if fs.NArg() != 0 {
		return DeleteResurrectedCloudConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.SnapshotManifest) == "" || strings.TrimSpace(cfg.StageResultJSON) == "" || strings.TrimSpace(cfg.MetadataResultJSON) == "" || strings.TrimSpace(cfg.OutputDir) == "" {
		return DeleteResurrectedCloudConfig{}, errors.New("--snapshot-manifest、--stage-result、--metadata-result、--output は必須です")
	}
	return cfg, nil
}

func parseSalvageMetadataRestoreFlags(args []string) (SalvageMetadataRestoreConfig, error) {
	fs := flag.NewFlagSet("salvage-restore-metadata", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := SalvageMetadataRestoreConfig{}
	fs.StringVar(&cfg.ValidationJSON, "validation", "", "salvage-validation.json（必須）")
	fs.StringVar(&cfg.TagResultJSON, "tag-result", "", "tag-result.json（必須）")
	fs.StringVar(&cfg.StageResultJSON, "stage-result", "", "163曲完了済みstage-batch-result.json（必須）")
	fs.StringVar(&cfg.OutputDir, "output", "", "メタデータ復元計画・結果の出力先（必須）")
	fs.BoolVar(&cfg.Execute, "execute", false, "新163曲へ元メタデータを復元し、音声不変を検証する")
	if err := fs.Parse(args); err != nil {
		return SalvageMetadataRestoreConfig{}, err
	}
	if fs.NArg() != 0 {
		return SalvageMetadataRestoreConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.ValidationJSON) == "" || strings.TrimSpace(cfg.TagResultJSON) == "" || strings.TrimSpace(cfg.StageResultJSON) == "" || strings.TrimSpace(cfg.OutputDir) == "" {
		return SalvageMetadataRestoreConfig{}, errors.New("--validation、--tag-result、--stage-result、--output は必須です")
	}
	return cfg, nil
}

func parseRestorePlaylistBatchFlags(args []string) (RestorePlaylistBatchConfig, error) {
	fs := flag.NewFlagSet("restore-playlist-batch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := RestorePlaylistBatchConfig{}
	fs.StringVar(&cfg.SnapshotJSONs, "snapshots", "", "target-snapshot.jsonのカンマ区切り（必須）")
	fs.StringVar(&cfg.SnapshotManifest, "snapshot-manifest", "", "snapshot-target-batchの完了済みmanifest.json（--snapshotsとのどちらか一方）")
	fs.StringVar(&cfg.RebaseSnapshotManifest, "rebase-snapshot-manifest", "", "同期後に再発行された残存対象の完了済みmanifest.json（必要時のみ--prior-delete-resultと併用）")
	fs.StringVar(&cfg.PriorDeleteResult, "prior-delete-result", "", "rebase manifestに含まれない先行削除対象のbatch-delete-result.json")
	fs.StringVar(&cfg.StageRunDirs, "stage-runs", "", "検証済みstage-restore実行ディレクトリのカンマ区切り（必須）")
	fs.StringVar(&cfg.StageBatchResult, "stage-batch-result", "", "stage-restore-batchの完了済みstage-batch-result.json（--stage-runsとのどちらか一方）")
	fs.StringVar(&cfg.OutputDir, "output", "", "バッチ影復元のドライラン・実行記録ディレクトリ（必須）")
	fs.StringVar(&cfg.Label, "label", time.Now().Format("20060102-150405"), "影・保全プレイリスト名へ付ける一意なラベル")
	fs.BoolVar(&cfg.AllowCloudPending, "allow-cloud-pending", false, "ローカル音源の完全検証済みfile trackならクラウド状態unknown/空でもプレイリスト復元を許可する")
	fs.BoolVar(&cfg.Execute, "execute", false, "全影プレイリストを作成・全順序検証後、正式名へ昇格する")
	fs.BoolVar(&cfg.Resume, "resume", false, "安全停止後の検証済み影プレイリストを再照合し、正式昇格だけを再開する（--execute必須）")
	if err := fs.Parse(args); err != nil {
		return RestorePlaylistBatchConfig{}, err
	}
	if fs.NArg() != 0 {
		return RestorePlaylistBatchConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if (strings.TrimSpace(cfg.SnapshotJSONs) == "") == (strings.TrimSpace(cfg.SnapshotManifest) == "") || (strings.TrimSpace(cfg.StageRunDirs) == "") == (strings.TrimSpace(cfg.StageBatchResult) == "") || strings.TrimSpace(cfg.OutputDir) == "" {
		return RestorePlaylistBatchConfig{}, errors.New("--snapshots/--snapshot-manifestの一方、--stage-runs/--stage-batch-resultの一方、および--outputが必須です")
	}
	if (strings.TrimSpace(cfg.RebaseSnapshotManifest) == "") != (strings.TrimSpace(cfg.PriorDeleteResult) == "") {
		return RestorePlaylistBatchConfig{}, errors.New("--rebase-snapshot-manifestと--prior-delete-resultは両方指定するか、両方省略してください")
	}
	if strings.TrimSpace(cfg.Label) == "" || strings.ContainsAny(cfg.Label, "/:\n\r\t") {
		return RestorePlaylistBatchConfig{}, errors.New("--label は空でなく、/ : 改行 タブを含まない値にしてください")
	}
	if cfg.Resume && !cfg.Execute {
		return RestorePlaylistBatchConfig{}, errors.New("--resumeには--executeが必須です")
	}
	return cfg, nil
}

func parseDeleteSnapshottedBatchFlags(args []string) (DeleteSnapshottedBatchConfig, error) {
	fs := flag.NewFlagSet("delete-snapshotted-batch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := DeleteSnapshottedBatchConfig{}
	fs.StringVar(&cfg.SnapshotJSONs, "snapshots", "", "target-snapshot.jsonのカンマ区切り（2件以上、必須）")
	fs.StringVar(&cfg.SnapshotManifest, "snapshot-manifest", "", "snapshot-target-batchのmanifest.json（--snapshotsとのどちらか一方）")
	fs.StringVar(&cfg.OutputDir, "output", "", "バッチ削除ドライラン・実行記録ディレクトリ（必須）")
	fs.BoolVar(&cfg.Execute, "execute", false, "全状態を再照合しながらshared trackを記録順に削除する")
	fs.BoolVar(&cfg.Resume, "resume", false, "安全停止した既存の実行記録を検証する（--execute併用時だけ未削除曲から再開）")
	if err := fs.Parse(args); err != nil {
		return DeleteSnapshottedBatchConfig{}, err
	}
	if fs.NArg() != 0 {
		return DeleteSnapshottedBatchConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if (strings.TrimSpace(cfg.SnapshotJSONs) == "") == (strings.TrimSpace(cfg.SnapshotManifest) == "") || strings.TrimSpace(cfg.OutputDir) == "" {
		return DeleteSnapshottedBatchConfig{}, errors.New("--snapshots と --snapshot-manifest のどちらか一方、および --output は必須です")
	}
	return cfg, nil
}

func parseTargetSnapshotBatchFlags(args []string) (TargetSnapshotBatchConfig, error) {
	fs := flag.NewFlagSet("snapshot-target-batch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := TargetSnapshotBatchConfig{}
	fs.StringVar(&cfg.RecoveryPlanJSON, "plan", "", "recovery-plan.json（必須）")
	fs.StringVar(&cfg.OutputDir, "output", "", "全対象スナップショットと再開用manifestの出力先（必須）")
	if err := fs.Parse(args); err != nil {
		return TargetSnapshotBatchConfig{}, err
	}
	if fs.NArg() != 0 {
		return TargetSnapshotBatchConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.RecoveryPlanJSON) == "" || strings.TrimSpace(cfg.OutputDir) == "" {
		return TargetSnapshotBatchConfig{}, errors.New("--plan と --output は必須です")
	}
	return cfg, nil
}

func parseVerifySnapshotPlaylistsFlags(args []string) (VerifySnapshotPlaylistsConfig, error) {
	fs := flag.NewFlagSet("verify-snapshot-playlists", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := VerifySnapshotPlaylistsConfig{}
	fs.StringVar(&cfg.SnapshotManifest, "snapshot-manifest", "", "完了済みsnapshot-target-batch manifest.json（必須）")
	fs.StringVar(&cfg.DeleteResult, "delete-result", "", "途中まで実行したbatch-delete-result.json（指定時は削除済み旧IDを基準から除外）")
	if err := fs.Parse(args); err != nil {
		return VerifySnapshotPlaylistsConfig{}, err
	}
	if fs.NArg() != 0 {
		return VerifySnapshotPlaylistsConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.SnapshotManifest) == "" {
		return VerifySnapshotPlaylistsConfig{}, errors.New("--snapshot-manifest は必須です")
	}
	return cfg, nil
}

func parseRestorePlaylistShadowFlags(args []string) (RestorePlaylistShadowConfig, error) {
	fs := flag.NewFlagSet("restore-playlist-shadow", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := RestorePlaylistShadowConfig{}
	fs.StringVar(&cfg.SnapshotJSON, "snapshot", "", "snapshot-targetで生成したtarget-snapshot.json（必須）")
	fs.StringVar(&cfg.StageRunDir, "stage-run", "", "検証済みstage-restore --executeの実行ディレクトリ（必須）")
	fs.StringVar(&cfg.OutputDir, "output", "", "影プレイリストのドライラン・実行記録ディレクトリ（必須）")
	fs.StringVar(&cfg.Label, "label", time.Now().Format("20060102-150405"), "影・保全プレイリスト名へ付ける一意なラベル")
	fs.BoolVar(&cfg.Execute, "execute", false, "影プレイリストを作成・全順序検証し、検証成功時だけ正式名へ昇格する")
	if err := fs.Parse(args); err != nil {
		return RestorePlaylistShadowConfig{}, err
	}
	if fs.NArg() != 0 {
		return RestorePlaylistShadowConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.SnapshotJSON) == "" || strings.TrimSpace(cfg.StageRunDir) == "" || strings.TrimSpace(cfg.OutputDir) == "" {
		return RestorePlaylistShadowConfig{}, errors.New("--snapshot、--stage-run、--output は必須です")
	}
	if strings.TrimSpace(cfg.Label) == "" || strings.ContainsAny(cfg.Label, "/:\n\r\t") {
		return RestorePlaylistShadowConfig{}, errors.New("--label は空でなく、/ : 改行 タブを含まない値にしてください")
	}
	return cfg, nil
}

func parseDeleteSnapshottedFlags(args []string) (DeleteSnapshottedConfig, error) {
	fs := flag.NewFlagSet("delete-snapshotted", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := DeleteSnapshottedConfig{}
	fs.StringVar(&cfg.SnapshotJSON, "snapshot", "", "snapshot-targetで生成したtarget-snapshot.json（必須）")
	fs.StringVar(&cfg.OutputDir, "output", "", "削除ドライラン・実行記録ディレクトリ（必須）")
	fs.BoolVar(&cfg.Execute, "execute", false, "事前スナップショットと完全一致するshared trackを1曲だけ削除する")
	if err := fs.Parse(args); err != nil {
		return DeleteSnapshottedConfig{}, err
	}
	if fs.NArg() != 0 {
		return DeleteSnapshottedConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.SnapshotJSON) == "" {
		return DeleteSnapshottedConfig{}, errors.New("--snapshot は必須です")
	}
	if strings.TrimSpace(cfg.OutputDir) == "" {
		return DeleteSnapshottedConfig{}, errors.New("--output は必須です")
	}
	return cfg, nil
}

func parseTargetSnapshotFlags(args []string) (TargetSnapshotConfig, error) {
	now := time.Now()
	fs := flag.NewFlagSet("snapshot-target", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := TargetSnapshotConfig{}
	fs.StringVar(&cfg.RecoveryPlanJSON, "plan", "", "recovery-plan.json（必須）")
	fs.StringVar(&cfg.PersistentID, "persistent-id", "", "削除前に保全・検証するMusic Persistent ID（必須）")
	fs.StringVar(&cfg.OutputDir, "output", filepath.Join("runs", "target-snapshot-"+now.Format("20060102-150405")), "新規スナップショット出力先")
	if err := fs.Parse(args); err != nil {
		return TargetSnapshotConfig{}, err
	}
	if fs.NArg() != 0 {
		return TargetSnapshotConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.RecoveryPlanJSON) == "" {
		return TargetSnapshotConfig{}, errors.New("--plan は必須です")
	}
	if strings.TrimSpace(cfg.PersistentID) == "" {
		return TargetSnapshotConfig{}, errors.New("--persistent-id は必須です")
	}
	return cfg, nil
}

func parseDownloadProbeFlags(args []string) (DownloadProbeConfig, error) {
	now := time.Now()
	fs := flag.NewFlagSet("probe-downloads", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := DownloadProbeConfig{}
	fs.StringVar(&cfg.RecoveryPlanJSON, "plan", "", "recovery-plan.json（必須）")
	fs.StringVar(&cfg.OutputDir, "output", filepath.Join("runs", "download-probes-"+now.Format("20060102-150405")), "プローブ計画と結果の出力先")
	fs.StringVar(&cfg.Actions, "actions", "", "対象actionのカンマ区切り（空ならdownload_probe_全て）")
	fs.IntVar(&cfg.Skip, "skip", 0, "並べ替え後の先頭N曲を飛ばす（0は先頭から）")
	fs.IntVar(&cfg.Limit, "limit", 0, "先頭N曲だけ対象（0は無制限）")
	fs.DurationVar(&cfg.Timeout, "timeout", 15*time.Second, "1曲ごとの結果待機時間")
	fs.BoolVar(&cfg.Execute, "execute", false, "Musicへ1曲ずつダウンロード命令を送り、既知の破損ダイアログだけ閉じる")
	if err := fs.Parse(args); err != nil {
		return DownloadProbeConfig{}, err
	}
	if fs.NArg() != 0 {
		return DownloadProbeConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.RecoveryPlanJSON) == "" {
		return DownloadProbeConfig{}, errors.New("--plan は必須です")
	}
	if cfg.Skip < 0 || cfg.Limit < 0 {
		return DownloadProbeConfig{}, errors.New("--skip と --limit は0以上で指定してください")
	}
	if cfg.Timeout < 2*time.Second || cfg.Timeout > 2*time.Minute {
		return DownloadProbeConfig{}, errors.New("--timeout は2秒〜2分で指定してください")
	}
	return cfg, nil
}

func parseSalvageVerifyFlags(args []string) (SalvageVerifyConfig, error) {
	fs := flag.NewFlagSet("salvage-verify", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := SalvageVerifyConfig{}
	fs.StringVar(&cfg.ManifestJSON, "manifest", "/Volumes/2TB HDD/iTunesMatchSalvage/salvage-manifest.json", "救出manifest（通常は指定不要）")
	fs.StringVar(&cfg.RecoveryPlanJSON, "plan", "runs/final-recovery-plan-with-no-source-20260715/recovery-plan.json", "188曲の復旧計画（通常は指定不要）")
	fs.StringVar(&cfg.MusicXML, "music-xml", "runs/final-post-restore-audit-20260715/music-library.xml", "元タグを保持する監査XML（通常は指定不要）")
	fs.StringVar(&cfg.OutputDir, "output", "/Volumes/2TB HDD/iTunesMatchSalvage/validation", "検証結果出力先（通常は指定不要）")
	if err := fs.Parse(args); err != nil {
		return SalvageVerifyConfig{}, err
	}
	if fs.NArg() != 0 {
		return SalvageVerifyConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	return cfg, nil
}

func parseSalvageTagFlags(args []string) (SalvageTagConfig, error) {
	fs := flag.NewFlagSet("salvage-tag-copies", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := SalvageTagConfig{}
	fs.StringVar(&cfg.ValidationJSON, "validation", "/Volumes/2TB HDD/iTunesMatchSalvage/validation/salvage-validation.json", "salvage-verifyの正常音源一覧（通常は指定不要）")
	fs.StringVar(&cfg.OutputDir, "output", "/Volumes/2TB HDD/iTunesMatchSalvage/tagged-v2", "タグ付きコピー出力先（通常は指定不要）")
	fs.BoolVar(&cfg.Execute, "execute", false, "救出原本を変更せずタグ付きコピーを生成する")
	if err := fs.Parse(args); err != nil {
		return SalvageTagConfig{}, err
	}
	if fs.NArg() != 0 {
		return SalvageTagConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	return cfg, nil
}

func parseSalvageArtworkFlags(args []string) (SalvageArtworkConfig, error) {
	fs := flag.NewFlagSet("salvage-export-artwork", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := SalvageArtworkConfig{}
	fs.StringVar(&cfg.ValidationJSON, "validation", "/Volumes/2TB HDD/iTunesMatchSalvage/validation/salvage-validation.json", "salvage-verifyの元メタデータ一覧（通常は指定不要）")
	fs.StringVar(&cfg.OutputDir, "output", "/Volumes/2TB HDD/iTunesMatchSalvage/artwork", "ジャケット保全先（通常は指定不要）")
	fs.BoolVar(&cfg.Execute, "execute", false, "Musicを変更せず現在のクラウド項目からジャケットを複製する")
	if err := fs.Parse(args); err != nil {
		return SalvageArtworkConfig{}, err
	}
	if fs.NArg() != 0 {
		return SalvageArtworkConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	return cfg, nil
}

func parseSalvageRestorePlanFlags(args []string) (SalvageRestorePlanConfig, error) {
	fs := flag.NewFlagSet("salvage-restore-plan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := SalvageRestorePlanConfig{}
	fs.StringVar(&cfg.ValidationJSON, "validation", "/Volumes/2TB HDD/iTunesMatchSalvage/validation/salvage-validation.json", "最終salvage-validation.json（通常は指定不要）")
	fs.StringVar(&cfg.TagResultJSON, "tag-result", "/Volumes/2TB HDD/iTunesMatchSalvage/tagged-v2/tag-result.json", "検証済みタグ付きコピー結果（通常は指定不要）")
	fs.StringVar(&cfg.ManifestJSON, "manifest", "/Volumes/2TB HDD/iTunesMatchSalvage/salvage-manifest.json", "取得manifest（通常は指定不要）")
	fs.StringVar(&cfg.RecoveryPlanJSON, "recovery-plan", "runs/final-recovery-plan-with-no-source-20260715/recovery-plan.json", "元プレイリスト所属を持つ復旧計画（通常は指定不要）")
	fs.StringVar(&cfg.ArtworkResultJSON, "artwork-result", "", "ジャケット結果（任意）")
	fs.StringVar(&cfg.OutputDir, "output", "/Volumes/2TB HDD/iTunesMatchSalvage/restore-plan", "読み取り専用復元計画の出力先（通常は指定不要）")
	if err := fs.Parse(args); err != nil {
		return SalvageRestorePlanConfig{}, err
	}
	if fs.NArg() != 0 {
		return SalvageRestorePlanConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	return cfg, nil
}

func parseSalvageCutoverPreflightFlags(args []string) (SalvageCutoverPreflightConfig, error) {
	fs := flag.NewFlagSet("salvage-cutover-preflight", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := SalvageCutoverPreflightConfig{}
	fs.StringVar(&cfg.RestorePlanJSON, "restore-plan", "/Volumes/2TB HDD/iTunesMatchSalvage/restore-plan-163/salvage-restore-plan.json", "163曲の最終salvage復元計画（通常は指定不要）")
	fs.StringVar(&cfg.MediaRoot, "media-root", "/Volumes/2TB HDD/Music", "Musicメディアルート（通常は指定不要）")
	fs.StringVar(&cfg.OutputDir, "output", filepath.Join("runs", "salvage-cutover-preflight-"+time.Now().Format("20060102-150405")), "読み取り専用プリフライト出力先")
	if err := fs.Parse(args); err != nil {
		return SalvageCutoverPreflightConfig{}, err
	}
	if fs.NArg() != 0 {
		return SalvageCutoverPreflightConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	return cfg, nil
}

func parseRecoveryPlanFlags(args []string) (RecoveryPlanConfig, error) {
	now := time.Now()
	fs := flag.NewFlagSet("recovery-plan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := RecoveryPlanConfig{}
	fs.StringVar(&cfg.AuditJSON, "audit", "", "メタデータ付き監査のaudit.json（必須）")
	fs.StringVar(&cfg.OutputDir, "output", filepath.Join("runs", "recovery-plan-"+now.Format("20060102-150405")), "復旧計画の出力先")
	if err := fs.Parse(args); err != nil {
		return RecoveryPlanConfig{}, err
	}
	if fs.NArg() != 0 {
		return RecoveryPlanConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.AuditJSON) == "" {
		return RecoveryPlanConfig{}, errors.New("--audit は必須です")
	}
	return cfg, nil
}

func parseReplaceStagedFlags(args []string) (ReplaceStagedConfig, error) {
	fs := flag.NewFlagSet("replace-staged", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := ReplaceStagedConfig{}
	fs.StringVar(&cfg.RunDir, "run", "", "検証済みstage-restore実行記録ディレクトリ（必須）")
	fs.BoolVar(&cfg.Execute, "execute-delete-old", false, "壊れた元shared trackを1曲だけ削除し、プレイリストへローカル曲を追加する")
	if err := fs.Parse(args); err != nil {
		return ReplaceStagedConfig{}, err
	}
	if fs.NArg() != 0 {
		return ReplaceStagedConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.RunDir) == "" {
		return ReplaceStagedConfig{}, errors.New("--run は必須です")
	}
	return cfg, nil
}

func parseStageVerifyFlags(args []string) (StageVerifyConfig, error) {
	fs := flag.NewFlagSet("stage-verify", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := StageVerifyConfig{}
	fs.StringVar(&cfg.RunDir, "run", "", "stage-restore --execute の実行記録ディレクトリ（必須）")
	if err := fs.Parse(args); err != nil {
		return StageVerifyConfig{}, err
	}
	if fs.NArg() != 0 {
		return StageVerifyConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.RunDir) == "" {
		return StageVerifyConfig{}, errors.New("--run は必須です")
	}
	return cfg, nil
}

func parseStageRestoreFlags(args []string) (StageRestoreConfig, error) {
	now := time.Now()
	fs := flag.NewFlagSet("stage-restore", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := StageRestoreConfig{}
	fs.StringVar(&cfg.AuditJSON, "audit", "", "監査で生成したaudit.json（必須）")
	fs.StringVar(&cfg.PersistentID, "persistent-id", "", "復元候補のMusic Persistent ID（必須）")
	fs.StringVar(&cfg.MediaRoot, "media-root", "", "保存先のMusic音源ルート（未指定時は監査設定を使用）")
	fs.StringVar(&cfg.OutputDir, "output", filepath.Join("runs", "stage-"+now.Format("20060102-150405")), "計画と実行記録の出力先")
	fs.StringVar(&cfg.StagingPlaylist, "staging-playlist", "itunes_sync 復元確認", "追加先の検証用プレイリスト")
	fs.BoolVar(&cfg.ExpectOldRemoved, "expect-old-removed", false, "旧クラウドIDの削除反映完了後であることを必須にする")
	fs.BoolVar(&cfg.Execute, "execute", false, "検証済み音源をコピーしてMusicへ追加する（削除はしない）")
	if err := fs.Parse(args); err != nil {
		return StageRestoreConfig{}, err
	}
	if fs.NArg() != 0 {
		return StageRestoreConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.AuditJSON) == "" {
		return StageRestoreConfig{}, errors.New("--audit は必須です")
	}
	if strings.TrimSpace(cfg.PersistentID) == "" {
		return StageRestoreConfig{}, errors.New("--persistent-id は必須です")
	}
	return cfg, nil
}

func parseStageRestoreBatchFlags(args []string) (StageRestoreBatchConfig, error) {
	fs := flag.NewFlagSet("stage-restore-batch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := StageRestoreBatchConfig{}
	fs.StringVar(&cfg.AuditJSON, "audit", "", "同期リセット後のaudit.json（必須）")
	fs.StringVar(&cfg.SnapshotManifest, "snapshot-manifest", "", "削除に使用した完了済みスナップショットmanifest.json（必須）")
	fs.StringVar(&cfg.OutputDir, "output", "", "一括再登録計画・結果の出力先（必須）")
	fs.StringVar(&cfg.StagingPlaylist, "staging-playlist", "itunes_sync 復元確認", "追加先の検証用プレイリスト")
	fs.BoolVar(&cfg.Execute, "execute", false, "旧ID全件0を確認し、251音源を順次Musicへ追加する")
	if err := fs.Parse(args); err != nil {
		return StageRestoreBatchConfig{}, err
	}
	if fs.NArg() != 0 {
		return StageRestoreBatchConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if strings.TrimSpace(cfg.AuditJSON) == "" || strings.TrimSpace(cfg.SnapshotManifest) == "" || strings.TrimSpace(cfg.OutputDir) == "" {
		return StageRestoreBatchConfig{}, errors.New("--audit、--snapshot-manifest、--output は必須です")
	}
	return cfg, nil
}

func parseSafetyBackupFlags(args []string) (SafetyBackupConfig, error) {
	now := time.Now()
	fs := flag.NewFlagSet("safety-backup", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := SafetyBackupConfig{}
	fs.StringVar(&cfg.LibraryPackage, "library-package", "/Users/shinderumanm/Music/Music/Music Library.musiclibrary", "現在のMusicライブラリパッケージ")
	fs.StringVar(&cfg.PreviousLibraries, "previous-libraries", "/Users/shinderumanm/Music/Music/Previous Libraries.localized", "以前のMusicライブラリ群")
	fs.StringVar(&cfg.OutputDir, "output", filepath.Join("safety-backups", now.Format("20060102-150405")), "このMac上の安全バックアップ先")
	fs.StringVar(&cfg.MirrorDir, "mirror", "", "別ドライブ上の二重バックアップ先")
	fs.StringVar(&cfg.AuditDir, "audit-dir", "", "一緒に保全する監査ディレクトリ")
	fs.BoolVar(&cfg.SkipQuitMusic, "skip-quit-music", false, "Musicを終了せずコピーする（非推奨）")
	if err := fs.Parse(args); err != nil {
		return SafetyBackupConfig{}, err
	}
	if fs.NArg() != 0 {
		return SafetyBackupConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	return cfg, nil
}

func parseAuditFlags(args []string) (AuditConfig, error) {
	now := time.Now()
	defaultOutput := filepath.Join("runs", now.Format("20060102-150405"))
	workers := runtime.NumCPU() / 2
	if workers < 2 {
		workers = 2
	}
	if workers > 6 {
		workers = 6
	}

	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := AuditConfig{}
	fs.StringVar(&cfg.MediaRoot, "media-root", "/Volumes/2TB HDD/Music/Music", "Musicのローカル音源ルート")
	fs.StringVar(&cfg.BackupRoot, "backup-root", "/Users/shinderumanm/Downloads/Music", "Android由来バックアップのルート")
	fs.StringVar(&cfg.OutputDir, "output", defaultOutput, "監査レポートの出力先")
	fs.StringVar(&cfg.MusicXML, "music-xml", "", "既存のMusicライブラリXML（未指定時はMusicから読み取り専用で書き出す）")
	fs.StringVar(&cfg.CloudJSON, "cloud-json", "", "既存のクラウド状況JSON（未指定時はMusicから読み取る）")
	fs.IntVar(&cfg.Workers, "workers", workers, "音源メタデータを読む並列数")
	fs.BoolVar(&cfg.SkipMusic, "skip-music", false, "Musicアプリを読まずファイル差分だけ監査する")
	fs.BoolVar(&cfg.SkipMetadata, "skip-metadata", false, "音源タグを読まず高速なパス差分だけ取得する")
	fs.BoolVar(&cfg.KeepSnapshots, "keep-snapshots", true, "Music XMLとクラウド状況JSONを監査出力に保存する")

	if err := fs.Parse(args); err != nil {
		return AuditConfig{}, err
	}
	if fs.NArg() != 0 {
		return AuditConfig{}, fmt.Errorf("余分な引数があります: %v", fs.Args())
	}
	if cfg.Workers < 1 || cfg.Workers > 32 {
		return AuditConfig{}, fmt.Errorf("workers は1〜32で指定してください: %d", cfg.Workers)
	}
	return cfg, nil
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `itunes-sync - iTunes Match / Music 復旧監査ツール

使い方:
  itunes-sync audit [オプション]
  itunes-sync safety-backup [オプション]
  itunes-sync stage-restore [オプション]
  itunes-sync stage-restore-batch --audit PATH --snapshot-manifest PATH --output PATH [--execute]
  itunes-sync stage-verify --run PATH
  itunes-sync replace-staged --run PATH [--execute-delete-old]
  itunes-sync recovery-plan --audit PATH [--output PATH]
  itunes-sync probe-downloads --plan PATH [--actions LIST] [--skip N] [--limit N] [--execute]
  itunes-sync salvage-verify
  itunes-sync salvage-tag-copies [--execute]
  itunes-sync salvage-export-artwork [--execute]
  itunes-sync salvage-restore-plan
  itunes-sync salvage-restore-metadata --validation PATH --tag-result PATH --stage-result PATH --output PATH [--execute]
  itunes-sync snapshot-target --plan PATH --persistent-id ID [--output PATH]
  itunes-sync snapshot-target-batch --plan PATH --output PATH
  itunes-sync verify-snapshot-playlists --snapshot-manifest PATH
  itunes-sync delete-snapshotted --snapshot PATH --output PATH [--execute]
  itunes-sync delete-snapshotted-batch --snapshots PATH,PATH --output PATH [--execute]
  itunes-sync delete-resurrected-cloud-batch --snapshot-manifest PATH --stage-result PATH --metadata-result PATH --output PATH [--execute]
  itunes-sync restore-playlist-shadow --snapshot PATH --stage-run PATH --output PATH [--label TEXT] [--execute]
  itunes-sync restore-playlist-batch --snapshots PATH,PATH --stage-runs DIR,DIR --output PATH [--label TEXT] [--execute]
  itunes-sync version

auditと各コマンドの既定ドライランは読み取り専用です。明示的な--execute系の
フラグを付けない限り、Musicライブラリや音源を変更しません。

主なオプション:
  --media-root PATH   外付けMusic音源（既定: /Volumes/2TB HDD/Music/Music）
  --backup-root PATH  Android由来バックアップ（既定: ~/Downloads/Music）
  --output PATH       監査レポート出力先（既定: runs/実行日時）
  --music-xml PATH    既存XMLを使いMusicアプリからの書き出しを省略
  --cloud-json PATH   既存クラウド状況を使いMusicアプリの読み取りを省略
  --skip-music        ファイルシステムだけを監査
  --skip-metadata     タグを読まずパス差分だけを高速監査

stage-restore は既定でドライランです。--execute を付けても元曲やプレイリストを
削除せず、検証済みのローカル音源を検証用プレイリストへ追加するだけです。`)
}
