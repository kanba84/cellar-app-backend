# cellar-app-backend

cellar-app-backendは、ワインセラー管理アプリ用のGo製バックエンドAPIサーバーです。

## ディレクトリ構成

- `app/` : Goアプリケーション本体
  - `handler/` : 各種APIハンドラー
  - `middleware/` : ミドルウェア
  - `model/` : モデル定義
  - `service/` : ビジネスロジック
  - `main.go` : エントリーポイント
- `db/` : DB初期化用ファイル
  - `init/` : 初期データやリストアスクリプト
- `.env` : 環境変数設定
- `docker-compose.yml` : Docker Compose構成ファイル

## セットアップ

### 1. 必要なツール

- Go 1.20以降
- Docker, Docker Compose

### 2. 開発用サーバーの起動

#### Goで直接起動

```bash
cd app
# 依存パッケージのインストール
go mod tidy
# サーバー起動
go run .
```

#### バイナリをビルドして起動

```bash
cd app
# バイナリをビルド
go build -o cellar-app
# サーバー起動
./cellar-app
```

#### Docker Composeで起動

```bash
# 初回はビルドが必須
docker compose up --build -d

# 次回以降は以下のコマンドでOK
docker compose up -d
```

#### Raspberry Pi向けにビルドして起動

```bash
cd app
# Raspberry Pi用にバイナリをビルド
GOOS=linux GOARCH=arm GOARM=6 go build -o cellar-app
```

Raspberry Pi上でのサービス起動方法については[こちら](./launch-on-raspberry-pi.md)を参照

### 3. DB初期化

- `db/init/`配下のスクリプトやダンプファイルを利用

## データ設計・DB運用ドキュメント

DB のデータモデル、GORM `AutoMigrate` によるスキーマ管理、バックアップ／復元手順、データディクショナリは[`docs/data/`](./docs/data/README.md)を参照してください。データ設計に関する正本はこのリポジトリ内に置きます。

## MCP サーバー

backend と同じプロセス・HTTP サーバーで、公式 Go SDK の Streamable HTTP transport による MCP endpoint を常時提供します。専用の feature flag はありません。既存の待受ポートを使い、LAN 内の MCP クライアントから次の URL に接続してください。

- 通常の HTTP: `http://<Raspberry Pi の LAN アドレス>:8080/mcp`
- TLS 設定時: `https://<Raspberry Pi の LAN アドレス>:8443/mcp`

MCP は読み取り tool と、明示承認後に使う登録 tool を公開します。

- ワイン・ボトル: `list_wines`, `get_wine`, `list_bottles`, `get_bottle`
- マスタ: `list_countries`, `get_country`, `list_regions`, `get_region`, `list_wine_types`, `get_wine_type`, `list_appellations`, `get_appellation`, `list_designation_types`, `get_designation_type`
- 統計・スナップショット: `get_stats`, `get_wine_type_stats`, `get_country_stats`, `get_vintage_stats`, `get_inventory_trend`, `get_daily_snapshot`
- ワイン画像登録: `start_wine_registration`（MCP App表示）、`upload_pending_wine_label_image`（仮登録）、`get_pending_wine_label_image`（MCP Image Contentで返却）、`cancel_pending_wine_label_image`（仮登録取消）
- 登録: `search_wines`（候補検索）、`register_bottle`（既存ワインへのボトル追加）、`register_wine_and_bottle`（新規ワイン＋ボトル登録。`pending_wine_label_image_id`指定時は画像も正式化）

List tool は現在のサービス動作どおり全件を返し、暗黙の件数制限やページングはありません。ID は `1` から `2147483647`、日数は `0` または `1` から `3650` を指定できます。日数 `0` または省略時は既存サービスの 30 日既定値を使います。日次スナップショットの日付は `YYYY-MM-DD` 形式です。LLM 情報取得、作成・更新・削除、アップロード、スナップショット生成は公開しません。

書き込み tool は追加操作として注釈され、説明にも事前承認を要求します。ただし MCP の tool 呼び出しだけでは会話上のユーザー承認をサーバーが証明・強制できません。Claude 側の [wine-registration Skill](./wine-registration/SKILL.md) をインストールし、承認フローを運用してください。既存ワイン検索は最大20件で、生産者・銘柄の部分一致を候補として返します。空検索は拒否されます。仮登録レコードは`pending_wine_label_images`テーブルで管理し、MCP Appで選択したJPEG/PNG画像は5 MiB以下に検証され、`IMAGE_OUTPUT_DIR/.pending-wine-images/`に保存されます。所有者とMCPセッションをDBで確認してから画像を取得し、MCP Image Contentとして返します。仮登録は24時間で失効し、毎時のクリーンアップで削除されます。登録Toolへ`pending_wine_label_image_id`を渡すと、既存登録トランザクションでワインへ紐付け、`IMAGE_OUTPUT_DIR/`直下へ移動します。正式登録済みの画像はクリーンアップ対象外です。MCP HTTP リクエスト全体には8 MiBの上限を設けています。

MCP App UI資産は`MCP_APP_ORIGIN`配下の`/mcp-app/`から配信します。Docker Composeでは既定で`https://localhost`を設定し、Raspberry Piなど別ホストから利用する場合は、実際にアクセス可能な公開ホスト名に合わせて`.env`の`MCP_APP_ORIGIN`、TLS証明書、およびDNSを設定してください。画像保存先はComposeの`cellar_images`永続ボリューム（`/app/images`）です。直接起動する場合は`IMAGE_OUTPUT_DIR`で永続ディレクトリを指定してください。正式画像と従来のラベル画像は`/labels/:imageID`から取得します。

MCP tool の引数はJSONです。Claudeは`get_pending_wine_label_image`が返すMCP Image Contentを使ってラベルを解析し、検索・ユーザー確認後に登録します。画像を通常のテキスト/Base64としてClaudeに再送する方式ではありません。MCP Apps UIからの登録は別途Claude Hostで動作確認してください。

任意の `idempotency_key` は登録内容のSHA-256と結果IDを専用テーブルに保存し、同じキー・同じ要求の再送で同一結果を返します。キーは期限なしで保持され、異なる内容での再利用は拒否されます。キーなしの再送は重複登録を防がないため、タイムアウト時は自動再試行せず、まず検索で結果を照合してください。

MCP endpoint はCloudflare Access JWTで保護されます。Cloudflare Accessを経由せずbackendへ直接接続する `/mcp` リクエストは、Assertionがないため401になります。

### Cloudflare Access JWT 検証

`/mcp` は Cloudflare Access がオリジンリクエストに付与する `Cf-Access-Jwt-Assertion` を検証します。クライアントが送るアクセストークンではなく、このAssertionのRS256署名、Issuer、Audience、`exp`、`nbf` を確認します。公開鍵はJWKSから取得し、5分間キャッシュします。未知の`kid`またはキャッシュ期限切れ時はJWKSを再取得し、鍵を取得できない場合は認証を拒否します。設定不足・不正の場合、アプリケーションは起動しません。

必須の環境変数:

- `CLOUDFLARE_ACCESS_ISSUER`: Cloudflare Access team domain（例: `https://topgrove.cloudflareaccess.com`）。Zero TrustダッシュボードのTeam domainと一致させます。
- `CLOUDFLARE_ACCESS_AUD`: 対象AccessアプリケーションのApplication Audience (AUD) Tag。
- `CLOUDFLARE_ACCESS_JWKS_URL`: 任意。公開鍵URLを上書きします。未設定時はIssuerに`/cdn-cgi/access/certs`を付けたURLを使用します。

ローカル開発では、Cloudflare Zero Trust側のTeam domainとApplication Audienceを環境変数に設定し、Cloudflare Accessで保護されたURL経由でMCP接続を試してください。Composeの場合は `docker-compose.yml` を実行するディレクトリの `.env` にIssuerとAUDを設定します。backendへ直接接続する `/mcp` は意図的に認証を迂回できません。単体テストは外部ネットワークを使わず、テスト内で生成したRSA鍵を利用します。`/health` と一般APIにはこの認証を適用しません。認証失敗時はアプリケーションログのHTTP method、path、失敗理由分類を確認してください。JWTやそのクレームはログに出力されません。

## ライセンス

MIT License
