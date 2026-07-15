# iTunes Match復旧 最終レポート

最終更新: 2026-07-15 20:01 JST

## 結果

- Musicライブラリ: 24,861曲
- ローカル音源あり: 24,836曲
- ローカル音源なし: 25曲
  - `unknown`: 22曲
  - Store系`matched`: 3曲
- ローカル音源から復旧: 251曲
- ダウンロード一時ファイルから救出・復旧: 163曲
- 今回の復旧成功合計: 414曲
- 同名曲、別アレンジ、通常版、Remastered版の名前ベース削除: 0件

作業開始時の「418曲」は概算でした。全監査で対象を再分類すると、復旧対象は251＋188＝439曲で、414曲を復旧し、手元にもサーバーダウンロードにも正常音源がない25曲を一覧化する結果になりました。

## 音源検証

- 251曲は既存ローカル音源から再登録し、SHA-256・全編デコード・Music上の実ファイルを検証済み。
- 163曲はMusicが削除する直前の一時ファイルを保持して救出。
- 163/163曲で正常なAAC音声、期待再生時間、全編デコードを確認。
- XMLから曲名、アーティスト、アルバム、ディスク・トラック番号、年、ジャンル等を復元。
- Musicがファイル内タグを初回読取しなかったため、Musicへ元メタデータを再設定し、163/163曲で音声パケットSHA-256不変を確認。
- ジャケットはユーザー指定により復元対象外。

## プレイリスト

251曲の処理で次を全順序復元済み:

- アトリエシリーズ: 3,130曲
- よるのないくに: 142曲
- GAME: 17,553曲

163曲の処理で次を全順序復元済み:

- 物語シリーズ: 318曲
- ドラマCD: 516曲
- この素晴らしい世界に祝福を！_キャラクターコメンタリー: 14曲
- あとがたり: 8曲

後者4本は復元曲を各1曲ミュート再生し、4/4件で正しい曲IDと再生位置の進行を確認しました。作業用の復元前保持・canary・順序検証プレイリスト13件は削除済みです。`itunes_sync 復元確認`はユーザー確認用として残しています。

## クラウド同期

163曲の正式プレイリスト復元時点で、120曲が`uploaded`、43曲が`unknown`でした。Musicの同期処理開始は確認済みで、サーバー側の全件完了は今回の完了条件に含めていません。

削除済み旧クラウド参照が同期中に162件再出現しましたが、新ローカル曲と正式プレイリストを保持したまま、通常プレイリスト非所属・uploaded shared track・ローカル場所なしを確認して再削除しました。

## 未復旧25曲

一覧:

- ワークスペース: `runs/final-audit-20260715-live-locations/unrecoverable-25.csv`
- 保管先: `/Volumes/CodexVault/itunes_sync_final_20260715/final-reports/unrecoverable-25.csv`

22曲は`unknown`でローカル音源なしです。3曲（修羅場、YO、"Zigeunerweisen" サラサーテ）はStore系`matched`ですが、Music上で再生・ダウンロードできませんでした。

最終監査でこの25曲とは別に見つかった正常なクラウド専用2曲は、どちらも追加ダウンロードに成功し、ローカル場所を確認済みです。

## 最終証跡とストレージ整理

最終監査:

- `runs/final-audit-20260715-live-locations/summary.json`
- `runs/final-audit-20260715-live-locations/report.html`

最終保管先:

- `/Volumes/CodexVault/itunes_sync_final_20260715`
  - `iTunesMatchSalvage`: 救出原本、検証済みタグコピー、manifest
  - `final-reports`: 最終監査、未復旧一覧、プレイリスト再生、各バッチ結果

不要な一時安全コピーは削除済み:

- `/Volumes/Backup/itunes_sync_safety`（約147GB）
- `/Volumes/CodexVault/itunes_sync_safety`（約4.4GB）
- `/Volumes/CodexVault/itunes_sync_case_sensitive.sparsebundle`（約145GB）
- `/Volumes/2TB HDD/iTunesMatchSalvage`（CodexVaultへ検証コピー後に削除）

2TB HDDはCase-Sensitiveのまま作業しました。ユーザーが後日再フォーマットする予定です。

## ユーザーによる最後の確認

1. 別PCでクラウド同期完了後、正式プレイリストと任意の復元曲を再生する。
2. `itunes_sync 復元確認`でアップロード進行を確認し、不要になった時点でユーザーが削除する。
3. CodexVaultの`itunes_sync_final_20260715`を移動または削除する時期をユーザーが判断する。
4. Codexへ今回付与した権限を取り消す。対象候補はオーディオ録音、Musicの自動操作、System Events/アクセシビリティ、フルディスクアクセス。
