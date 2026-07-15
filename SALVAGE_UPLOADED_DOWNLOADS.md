# ダウンロード一時ファイル救出

MusicがiTunes Matchのダウンロードを最後まで受信した後、`server_file_corrupt`として一時ファイルを削除する場合の救出手順です。Musicが開いているファイル記述子を監視し、削除後も記述子を保持して、サイズ増加が止まった最大時点の内容をコピーします。

今回の実機作業では、手元に音源がなかった188曲を対象に実行し、`uploaded` 163曲を救出しました。残る`unknown` 22曲とStore系3曲は取得不能でした。

## 重要な性質

- Musicの終了・再起動、ライブラリへの追加、元ファイルの移動・削除は行いません。
- 出力済みの曲はmanifestを見てスキップするため、再実行できます。
- Persistent IDが変わった場合はメタデータで現在の曲へ解決します。曲名だけで曖昧な候補を選びません。
- 救出原本を直接変更せず、タグ復元は別コピーに対して行います。
- 一時ファイル取得後も、全編デコード、再生時間、AAC音声パケットの検証が必要です。

## 実行

確認だけ:

```sh
node scripts/salvage_uploaded_downloads.mjs
```

最初の1曲だけ:

```sh
node scripts/salvage_uploaded_downloads.mjs --execute --limit 1
```

全対象:

```sh
node scripts/salvage_uploaded_downloads.mjs --execute
```

Music側で再ダウンロードに再起動が必要な場合は、コマンド終了後に手動でMusicを再起動して同じコマンドを実行します。途中停止は`Ctrl-C`です。

既定の計画・監視先・出力先は今回の環境向けです。別環境では`--plan`、`--watch-root`、`--output`で明示してください。

## 出力

- `files/<Persistent ID> - <曲名>.m4a`: 各曲の最大候補
- `captures/<Persistent ID>/<日時>/*.raw`: 比較用の生候補
- `salvage-manifest.json`: サイズ、SHA-256、取得履歴、状態

今回の救出物とmanifestは最終的に次へ集約しました。

```text
/Volumes/CodexVault/itunes_sync_final_20260715/iTunesMatchSalvage
```

## 検証とタグ復元

救出物の検証:

```sh
go run . salvage-verify
```

原本を保持したまま、タグ付きコピーを作成:

```sh
# ドライラン
go run . salvage-tag-copies

# 実行
go run . salvage-tag-copies --execute
```

曲名、アーティスト、アルバム、トラック番号等を監査XMLから復元し、付与前後でAAC音声パケットSHA-256が変わっていないことと、全編デコードを検証します。Musicがファイルタグを読み込まない場合は、`salvage-restore-metadata`でMusic側の項目を復元します。

今回の最終結果は [RECOVERY_REPORT.md](RECOVERY_REPORT.md) を参照してください。
