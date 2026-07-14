# iTunes Library Restoration Tool

iTunes Matchでダウンロード不能になった楽曲をローカルバックアップから復旧し、破損したプレイリストを自動で再構築するコマンドラインツールです。

## 特徴

- 数万曲規模のライブラリに対応した高速な2段階比較方式
- ファイルパスとメタデータの両方を使用した正確な楽曲マッチング
- 復旧用プレイリストファイルの自動生成
- 詳細な処理レポートの出力

## 必要要件

- Go 1.19以降
- 対応音楽ファイル形式: MP3, M4A (AAC/ALAC), FLAC
- 対応プレイリスト形式: .m3u8 (#EXTINFタグを含む)

## インストール

```bash
# リポジトリをクローン
git clone <repository-url>
cd itunes-restoration

# 依存関係をインストール
go mod download

# ビルド
go build -o itunes-restoration
```

## 使用方法

### 基本的な実行方法

```bash
go run main.go \
  --itunes-path="/Volumes/2TB HDD/Music/Music/" \
  --backup-path="/Users/yourname/Desktop/backup_music/" \
  --playlist-path="/Users/yourname/Desktop/playlists/" \
  --output-path="/Users/yourname/Desktop/restoration_output/"
```

### Dry Runモード

ファイルを実際に書き込まずに、何が行われるかを確認できます。

```bash
go run main.go --dry-run
```

### Dry Runモードの詳細な挙動

`--dry-run` フラグを指定した場合、プログラムは以下の動作をします：

1.  **読み込みのみ実行**: コピー元のファイル（バックアップ、iTunesライブラリ）の読み込みとスキャンは通常通り実行されます。
2.  **書き込みのスキップ**: 以下のファイルシステムへの変更操作はすべてスキップされます。
    - 復旧用プレイリストフォルダの作成 (`restored_playlists/`)
    - 復旧用プレイリストファイル (`.m3u8`) の書き込み
    - レポートファイル (`restoration_report.txt`) の書き込み
3.  **シミュレーション結果の出力**: 本来書き込まれるはずだった内容や統計情報が、標準出力（コンソール）に表示されます。
    - 作成される予定のプレイリストファイル名と、それに含まれる曲数。
    - スキャン結果の統計（iTunesファイル数、バックアップファイル数、欠損数）。

安全に動作確認を行うため、初回実行時は必ず Dry Run モードで実行することを推奨します。

### コマンドライン引数

| 引数 | 説明 | 例 |
|------|------|-----|
| `--itunes-path` | iTunesが音楽ファイルを保存しているフォルダの絶対パス | `/Volumes/2TB HDD/Music/Music/` |
| `--backup-path` | バックアップ楽曲ファイルが格納されているルートフォルダの絶対パス | `/Users/yourname/Desktop/backup_music/` |
| `--playlist-path` | 復旧したい .m3u8 プレイリストファイルが格納されているフォルダの絶対パス | `/Users/yourname/Desktop/playlists/` |
| `--output-path` | 生成物を出力するフォルダの絶対パス | `/Users/yourname/Desktop/restoration_output/` |
| `--dry-run` | Dry Runモード（ファイルを書き込まずに実行内容を表示） | （フラグのみ） |

## 処理フロー

### フェーズ1: ライブラリ情報のスキャンと構築
- iTunesライブラリを再帰的にスキャン
- ファイルパスとメタデータのマップを構築

### フェーズ2: バックアップのスキャンと差分楽曲の特定
- バックアップフォルダを再帰的にスキャン
- ファイルパス比較による欠損候補の抽出
- メタデータ比較による完全欠損楽曲の特定

### フェーズ3: プレイリストの分析と復旧用ファイルの生成
- .m3u8 ファイルの #EXTINF 行をパース
- バックアップから該当楽曲を検索
- 復旧可能な楽曲のプレイリストを生成

### フェーズ4: 最終レポートの生成
- 処理結果の詳細レポートを出力

## 出力ファイル

処理完了後、`output-path` で指定したフォルダに以下のファイルが生成されます：

```
restoration_output/
├── restored_playlists/
│   ├── Playlist1_Restored.m3u8
│   ├── Playlist2_Restored.m3u8
│   └── ...
└── restoration_report.txt
```

### restored_playlists/
復元用のプレイリストファイルが格納されます。元のプレイリスト名に `_Restored` が付与されます。

### restoration_report.txt
処理の詳細レポートが記載されます：
- 処理日時と処理時間
- スキャンした楽曲数
- 特定された欠損楽曲数
- 生成したプレイリスト情報

## テスト

```bash
# すべてのテストを実行
go test -v

# カバレッジを確認
go test -cover
```

## 実装上の考慮点

- パス操作には `path/filepath` パッケージを使用してOS間の互換性を確保
- メタデータの読み込みには `github.com/dhowden/tag` を使用
- エラーハンドリングは明示的に行い、処理を中断せずレポートに記録
- 大文字小文字を区別しない文字列比較を実装

## ライセンス

MIT License

## 依存ライブラリ

- [github.com/dhowden/tag](https://github.com/dhowden/tag) - 音楽ファイルのメタデータ読み込み
