# OSS化に向けた依存ライセンス調査（AGPL検討）

調査日: 2026-10-18。目的は、コントロールプレーン本体をAGPL-3.0で公開する場合に、依存ライブラリのライセンスが障害にならないかの確認。法的助言ではない。公開前に弁護士の確認を受けること。

## 結論

- **ブロッカーはない。** Go・npmともに、GPL-2.0-only、SSPL、BUSL、商用限定などAGPLと非互換になるライセンスは見つからなかった。
- 調査時点で無かった`LICENSE`は、追加済み（下の「公開前にやること」）。
- 要対応は3点: ①SDK/CLI/protoのライセンス分離の判断、②著作権の集約方針（CLA/DCO）、③MPL-2.0（lightningcss）とNOTICE対応。

## 調査方法

- Go: `go list -deps -test ./...`で実際にビルドに入るモジュールを抽出し、各モジュールのLICENSEファイル本文から分類（スクリプトによる判定。全件が判定でき、不明は0件）。`sdk/go`と`proto/paas`は各モジュールで個別に確認。
- npm: `pnpm install --frozen-lockfile --ignore-scripts`後に`pnpm licenses list`（`--prod`と開発依存込みの両方）。

## 結果

### Go（本体、176モジュール）

| ライセンス | 件数 |
|---|---|
| Apache-2.0 | 110 |
| MIT | 37 |
| BSD-3-Clause | 25 |
| BSD-2-Clause | 3 |
| ISC | 1 |

`sdk/go`（Apache-2.0 2件、BSD-3 6件）と`proto/paas`（Apache-2.0 3件、BSD-3 4件）も全て寛容ライセンス。GPL/LGPL/MPL/EPLは0件。

### npm（`web/`）

| ライセンス | 本番依存 | 開発依存込み |
|---|---|---|
| MIT | 117 | 207 |
| Apache-2.0 | 33 | 39 |
| ISC | 9 | 13 |
| BSD-3-Clause | 2 | 4 |
| BSD-2-Clause | - | 2 |
| Apache-2.0 AND BSD-3-Clause（`@bufbuild/protobuf`） | 1 | 1 |
| 0BSD（`tslib`） | 1 | 1 |
| MIT-0 / CC0-1.0 / BlueOak-1.0.0 | - | 2 / 1 / 1 |
| **MPL-2.0**（`lightningcss`とそのプラットフォーム別パッケージ3件） | - | 3 |

AGPL-3.0はApache-2.0、MIT、BSD、ISC、0BSD、MIT-0、CC0、BlueOakの成果物を取り込める。

## 注意点

1. **MPL-2.0（lightningcss）**: 開発依存（ビルド時のCSS変換）のみで、成果物には含まれない見込み。MPL-2.0はAGPL-3.0と組み合わせ可能（MPL §3.3）。lightningcssを改変して再配布しない限り追加義務は無い。
2. **Apache-2.0の依存**: AGPL-3.0とは互換（GPL-2.0-onlyとだけ非互換）。配布物にはApache-2.0の`NOTICE`の集約を含める。
3. **配布物のライセンス表記**: コンテナイメージとWeb Consoleのバンドルに、依存のライセンス全文を同梱する。Goは`go-licenses report`、npmは`pnpm licenses`で生成できる。CIに入れて、新規依存にGPL系やSSPLが入ったら落とす。
4. **外部コンポーネント**: CloudNativePG、Knative、NATS、zot、SeaweedFS、Traefik、Hydra、ClickHouse、cert-manager、Flagger等は、別プロセスとして`deploy/`のマニフェストやHelm経由で導入する。minerva本体にリンクもコピーもしていないため、AGPLの対象にならない。`deploy/`にこれらのマニフェストや設定を同梱している場合は、各プロジェクトのライセンス表記を確認する。ClickHouse等で将来ライセンスが変わっていないかも、公開前に再確認する。
5. **検査の限界**: 今回確認したのはモジュール直下のLICENSEファイルの本文。デュアルライセンス表記、サブパッケージ単位の別ライセンス、`scripts/spike/`にコピーされたコードは未確認。

## 公開前にやること

実装済み（2026-10-18）:

- [x] ライセンス方針: 本体はAGPL-3.0-only、`cli/`・`sdk/go/`・`proto/`・`pkg/auditarchive/`はApache-2.0（[LICENSING.md](../LICENSING.md)）。`cli/`が`pkg/auditarchive`に依存するため、これもApache-2.0側に含めた
- [x] `LICENSE`（AGPL-3.0全文）と、Apache-2.0側の各ディレクトリ（`proto/paas`はGoモジュールの根）の`LICENSE`
- [x] 貢献ポリシー: DCO（`.github/workflows/dco.yml`、`docs/CONTRIBUTING.md`）
- [x] ソースヘッダ方針: ファイルごとのヘッダは付けず、ディレクトリ単位の`LICENSE`＋`LICENSING.md`で表す（大量の機械的な差分を避ける）
- [x] 依存ライセンス検査のCI化（`scripts/check-licenses.sh`。go-licensesは新しいGoツールチェーンで動かないためGoは`scripts/go-license-scan.py`で判定）と、Apache/AGPL境界の検査（`scripts/check-license-boundary.sh`）
- [x] AGPL §13: Tenant Console・Operator Consoleのナビゲーションに「Source code」リンク

残り（人の判断が必要）:

- [x] CLIのリリースへのライセンス・NOTICE同梱: `scripts/build-cli.sh`が`minerva-licenses.txt`と`minerva-operator-licenses.txt`を作る（`scripts/license-notices.py`。全5ターゲットの依存の和集合とGo標準ライブラリ）
- [ ] コンテナイメージ、Webバンドルへのサードパーティライセンス・NOTICE同梱（イメージを配布する時に必要。今はイメージを公開しない方針）
- [ ] 商標・ロゴの扱い（"minerva"の名称の利用条件）
- [ ] 弁護士によるレビュー
- [x] 公開先は`github.com/lon9/minerva`（新しく作るリポジトリ）。Goのモジュールパスも`github.com/lon9/minerva`にした
