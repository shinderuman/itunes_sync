# Go言語用 iTunesライブラリ及びプレイリスト復旧ツール仕様書

## 1. プロジェクト概要
iTunes Matchでダウンロード不能になった楽曲をローカルバックアップから復旧し、同時に破損したプレイリストを自動で再構築するためのコマンドラインツール。数万曲規模のライブラリに対応するため、2段階比較方式で差分抽出を高速化する。プレイリスト復旧は、復旧用の新しいプレイリストファイルを生成する方式で、ユーザーの手作業を最小限に抑える。

## 2. 前提条件
* **実行環境**: Go 1.19以降
* **必要なライブラリ**:
    * github.com/dhowden/tag: 音楽ファイルのメタデータ読み込み用
    * path/filepath: パス操作の簡略化のため（標準ライブラリ）
    * os, io, bufio, strings など、その他必要な標準ライブラリ
* **対象ファイル形式**: MP3, M4A (AAC/ALAC), FLAC等、dhowden/tagがサポートする形式
* **対象プレイリスト形式**: #EXTINFタグを含む .m3u8 ファイル

## 3. 入力
プログラム実行時に、以下のパスを引数で渡す。

| 引数名 | 説明 | 例 |
| :--- | :--- | :--- |
| `itunes-path` | iTunesが音楽ファイルを保存しているフォルダの絶対パス。 | /Volumes/2TB HDD/Music/Music/ |
| `backup-path` | バックアップ楽曲ファイルが格納されているルートフォルダの絶対パス。 | /Users/yourname/Desktop/backup_music/ |
| `playlist-path` | 復旧したい .m3u8 プレイリストファイルが格納されているフォルダの絶対パス。 | /Users/yourname/Desktop/playlists/ |
| `output-path` | 生成物を出力するフォルダの絶対パス。 | /Users/yourname/Desktop/restoration_output/ |

**実行コマンド例:**
```sh
go run main.go --itunes-path="/Volumes/2TB HDD/Music/Music/" --backup-path="/Users/yourname/Desktop/backup_music/" --playlist-path="/Users/yourname/Desktop/playlists/" --output-path="/Users/yourname/Desktop/restoration_output/"
```

## 4. 出力
`output-path` で指定されたフォルダ内に、以下のファイル・フォルダを生成する。

| 出力物名 | 説明 |
| :--- | :--- |
| restored_playlists/ | 復元用のプレイリストファイルが格納されるフォルダ。 |
| restored_playlists/[Original_Name]_Restored.m3u8 | 元のプレイリスト名に _Restored を付与した新しいプレイリストファイル。iTunesにインポート可能。 |
| restoration_report.txt | 復旧処理の詳細レポート。成功した曲数、失敗した曲数、復旧不可能な曲のリストなどを記載。 |

## 5. 処理フロー
### フェーズ1：ライブラリ情報のスキャンと構築
1.  itunes-path を再帰的にスキャンし、全音楽ファイルのリストを取得する。
2.  itunesPathSet: iTunes内の全ファイルの、{アーティスト名}/{アルバム名}/{ファイル名} からなる相対パスをキーとする map[string]struct{} (セット) を構築する。
3.  itunesMetadataMap: メタデータキーをキー、iTunes上のファイルのフルパスを値とする map[string]string (辞書) を構築する。

### フェーズ2：バックアップのスキャンと差分楽曲の特定
1.  backup-path を再帰的にスキャンし、全音楽ファイルのリストを取得する。
2.  【ステップ2-1：ファイルパス比較】バックアップの各ファイルの相対パスが itunesPathSet に存在するか確認し、存在しないものを「欠損候補リスト」に追加する。
3.  【ステップ2-2：メタデータ比較】「欠損候補リスト」の各ファイルのメタデータをdhowden/tagで読み込み、メタデータキーを生成する。
4.  生成したメタデータキーが itunesMetadataMap に存在しない場合、その曲を「完全に欠損した楽曲」とし、バックアップ上のフルパスを missingSongsPathSet に追加する。

### フェーズ3：プレイリストの分析と復旧用ファイルの生成
1.  playlist-path 内の全 .m3u8 ファイルを1つずつ処理する。
2.  各 .m3u8 ファイルの #EXTINF 行をパースし、曲名、アーティスト名、再生時間を抽出する。
3.  抽出した情報を元に、バックアップ楽曲群全体から該当する曲を検索する（アーティスト名、曲名、再生時間で絞り込み）。
4.  特定した曲のバックアップ上のフルパスが missingSongsPathSet に含まれている場合、その曲を「復旧可能」と判断し、リストに追加する。
5.  復旧可能な曲のリストが空でない場合、output-path/restored_playlists/ 内に [元のプレイリスト名]_Restored.m3u8 を作成し、復旧可能な曲のフルパスを書き込む。

### フェーズ4：最終レポートの生成
1.  output-path/restoration_report.txt を作成する。
2.  処理日時、スキャンした楽曲数、特定された欠損楽曲数、生成したプレイリスト情報などをレポートに記載する。

## 6. 実装上の考慮点
* パスの区切り文字は、OS間の互換性のため path/filepath パッケージを必ず使用すること。
* メタデータの表記揺れ（大文字小文字の統一、全角半角変換など）は、必要に応じて実装を検討する。
* エラーハンドリングは、Goの慣習に従い明示的に if err != nil でチェックし、処理を中断せずレポートに記録して続行すること。
* パフォーマンス向上のため、ディレクトリのスキャン処理にはgoroutineを活用した並列処理を検討する。
* メタデータキーは、fmt.Sprintf などを利用し、artist|album|title|duration のように一意な文字列を生成する。
