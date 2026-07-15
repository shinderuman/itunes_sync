# itunes-sync

macOSのMusic / iTunes Matchでダウンロード不能になった曲を監査し、手元の音源またはダウンロード中の一時ファイルから安全に復旧するためのツールです。曲、音源、プレイリストをPersistent IDとハッシュで追跡します。

今回の実機復旧は完了しています。結果は [RECOVERY_REPORT.md](RECOVERY_REPORT.md)、処理の全体像は [RECOVERY_FLOW.md](RECOVERY_FLOW.md) を参照してください。

## 安全原則

- `audit`を含む既定動作は読み取り専用またはドライランです。
- 削除はPersistent IDで対象を限定し、shared track・クラウド状態・ローカル場所・プレイリスト所属を直前確認します。
- 復元元とMusic上の実ファイルをSHA-256、AAC音声パケット、ffmpeg全編デコードで検証します。
- プレイリストは全Persistent ID順序を保存し、影プレイリストの全順序一致後だけ正式名へ昇格します。
- 同じ曲名、同じアルバム、通常版、Remastered版、別アレンジを名前だけで統合しません。
- 既存ファイルを上書きせず、各曲の完了結果をJSONへ記録します。

## 必要なもの

- macOS Music
- Go 1.19以降
- Node.js（ダウンロード一時ファイルの救出時のみ）
- `ffmpeg` / `ffprobe`

この環境では、古い`GOROOT`の影響を避けて次の形で実行します。

```sh
env -u GOROOT \
  GOCACHE=/private/tmp/itunes-sync-go-cache \
  GOMODCACHE=/Users/shinderumanm/gopath/pkg/mod \
  go test ./...
```

## 主なコマンド

### 全ライブラリ監査

```sh
go run . audit \
  --media-root '/Volumes/2TB HDD/Music/Music' \
  --backup-root "$HOME/Downloads/Music" \
  --output runs/audit-YYYYMMDD
```

`report.html`、`summary.json`、`audit.json`、`issues.csv`、Music XML、クラウド状態を出力します。Music XMLが直後のダウンロードやファイル移動を反映しない場合に備え、file trackの現在場所もMusicから直接取得します。

### 復旧計画

```sh
go run . recovery-plan \
  --audit runs/audit-YYYYMMDD/audit.json \
  --output runs/recovery-plan-YYYYMMDD
```

ローカル音源から復旧可能、クラウド取得試験、手元音源なし、手動確認へ分類します。同一ファイルを複数曲へ割り当てません。

### ダウンロード不能uploaded曲の救出

Musicがエラー確定時に削除する一時ファイルを、開いたファイル記述子から最大サイズまで保持してコピーします。

```sh
node scripts/salvage_uploaded_downloads.mjs --execute --limit 1
node scripts/salvage_uploaded_downloads.mjs --execute
```

詳細は [SALVAGE_UPLOADED_DOWNLOADS.md](SALVAGE_UPLOADED_DOWNLOADS.md) を参照してください。

### 削除前スナップショット

```sh
go run . snapshot-target-batch \
  --plan runs/recovery-plan/recovery-plan.json \
  --output runs/snapshots
```

対象、復元元SHA-256、全編デコード、通常プレイリストの全所属・位置・全順序を保存します。

### 検証付き一括削除

```sh
# ドライラン
go run . delete-snapshotted-batch \
  --snapshot-manifest runs/snapshots/manifest.json \
  --output runs/delete-batch

# 承認済み計画を実行
go run . delete-snapshotted-batch \
  --snapshot-manifest runs/snapshots/manifest.json \
  --output runs/delete-batch \
  --execute
```

各曲の直前・直後に旧IDとプレイリスト順序を検証します。途中停止後は`--resume`で完了済み先頭部分を再照合して続行できます。

### ローカル音源の一括再登録

```sh
go run . stage-restore-batch \
  --audit runs/preflight/audit.json \
  --snapshot-manifest runs/snapshots/manifest.json \
  --output runs/stage-batch \
  --staging-playlist 'itunes_sync 復元確認' \
  --execute
```

旧IDが0件であることを確認し、ローカル音源をMusicへ追加します。実ファイルのハッシュと全編デコードを曲ごとに記録します。

### プレイリスト全順序復元

```sh
go run . restore-playlist-batch \
  --snapshot-manifest runs/snapshots/manifest.json \
  --stage-batch-result runs/stage-batch/stage-batch-result.json \
  --output runs/playlist-batch \
  --label YYYYMMDD \
  --allow-cloud-pending \
  --execute
```

`--allow-cloud-pending`でも許可するのは検証済みローカルfile trackの`unknown`/空状態だけです。旧ID0件、音声パケット一致、保存場所、全順序一致は省略しません。

## 検証レベル

1. ファイル存在、通常ファイル、SHA-256
2. ffmpeg全編デコード
3. エンコード済み音声パケットSHA-256
4. Musicのfile track、Persistent ID、現在場所、メタデータ
5. プレイリストの曲数、重複回数、全ID順序
6. 正式プレイリスト内の復元曲をミュート再生し、現在曲IDと再生位置の進行を確認

## テスト

```sh
env -u GOROOT \
  GOCACHE=/private/tmp/itunes-sync-go-cache \
  GOMODCACHE=/Users/shinderumanm/gopath/pkg/mod \
  go test ./...
```

## ライセンス

[0BSD](LICENSE)。無保証で、作者の責任を明示的に制限しています。
