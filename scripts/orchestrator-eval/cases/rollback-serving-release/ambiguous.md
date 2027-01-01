カナリアで出した新しいReleaseが失敗した時、元のReleaseに戻せない。`RollbackRelease`を呼ぶと、対象が`Superseded`ではないと言って断られる。新しいReleaseがまだ成功していないので、元のReleaseは`Active`のまま、通信を受けている。

- 新しいReleaseに置き換わる途中で、まだ`Active`の元のReleaseにも、`RollbackRelease`で戻せるようにする。
- 既にApplicationが指しているReleaseへのロールバックは、何も変えずに成功させる。
- 一度も`Active`にならなかったReleaseは、今までどおり断る。
- Orchestratorは、この戻し方もロールバックとして扱い、カナリアの分析を飛ばす（Canaryの`skipAnalysis`）。Flaggerがそれを処理し終えるまでは、飛ばす設定を外さない。
