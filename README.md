# paracell-factory

`paracell-factory` は、GitHub Projects のボードからのチケットの取得、キュー登録、開始、実装、完了までを Temporal で回す worker です。Temporal サーバーは別に起動しておきます。

[paracell](https://github.com/hgsg11/paracell) とは別のリポジトリ・Go モジュール（`github.com/hgsg11/paracell-factory`）で、paracell のモジュールを require しません。ボードの列名、ラベル、agent への指示文は使う人の運用に固有なので、リリースのバイナリと設定ファイルでそのまま使うことも、フォークしてアダプタなどを変えることもできます（[フォークして使う](#フォークして使う)）。paracell は外部のシステムとして扱い、`gh` や `claude` と同じく PATH の `paracell` コマンドを呼びます。paracell との約束は次の 3 つだけです。

- 呼ぶコマンドと引数

  | すること | コマンド |
  | --- | --- |
  | チケットを開始する | `paracell start <ID> --headless` |
  | チケットを完了する | `paracell done <ID>` |
  | チケットを中止する | `paracell abandon <ID>` |
  | 開始前のチケットをキューから外す | `paracell dequeue <ID>` |
  | チケットの Cell で agent を動かす | `paracell enter <ID> -- claude -p ...` |

- 終了コード。0 なら成功（`start` は開始済みも成功、`done` はもうないチケットも成功、`dequeue` はキューにないチケットも成功）、0 以外なら失敗で、標準エラーの内容をエラーに付けます。`paracell start` が待ちで開始しなかったのか、ほかのエラーなのかは区別しません。
- Cell のブランチが `<prefix><ID>` という名前であること（[paracell の README](https://github.com/hgsg11/paracell)）。factory は Cell のディレクトリも prefix も知りません。
- `paracell enter` が要るので、paracell は 3.2.0 以上が必要です。

`<ID>` はチケットの ID です（[チケットの ID](#チケットの-id)）。paracell から見ると ID はただの文字列で、paracell は変えません。

キュー登録は、headless の `claude -p` が paracell-queue スキルで `paracell queue` を呼んで行います。

状態を持つのはボード（チケット管理）だけです。factory はチケットの状態を記録せず、データベースを持ちません。ログ（[ログ](#ログ)）はファイルに書きますが、記録であって状態ではなく、factory は読み返しません。workflow は目的ごとに分かれ、イベントやシグナルではつながりません。別の workflow に関わるのは、起動して入力を渡すときだけです。定期的な処理は Schedule が起動し、毎回ボードを読み直して決めます。トリガーを待って常駐する workflow はありません。

| workflow | ID | 起動 | すること |
| --- | --- | --- | --- |
| enqueue | `enqueue` | Schedule `paracell-enqueue`（5 分ごと） | Status が「実装待ち」で失敗ラベルの付いていない open な issue を古い順に、headless の `claude -p` が paracell-queue スキルでキューに登録し、agent が `queued` と報告したらカードを「キュー済み」にする |
| dispatch | `dispatch` | Schedule `paracell-dispatch`（30 秒ごと） | `maxImplementing` から「実装中」のカードの枚数を引いた空き枠のぶんだけ、「キュー済み」の open な issue をボードの順に `paracell start <ID> --headless` で開始し、カードを「実装中」にして `implement-<ID>` を起動する。`implement-<ID>` は待たず、覚えない。開始に失敗したチケットは飛ばして次へ進み、「キュー済み」に残って次の回にまた試す |
| implement | `implement-<ID>` | dispatch | `paracell enter <ID> -- claude -p` で Cell の中の agent に実装から PR 作成までを任せ、PR ができたらカードを「PRレビュー中」にする。agent が動いているあいだ 1 分ごとに issue を読み、not planned で閉じられていたら agent を止めてカードを動かさずに終わる。実装は ticket-to-pr-lite が担う（[実装の agent](#実装の-agent)）。agent は issue のリポジトリの worktree に `cd` で移って `/ticket-to-pr-lite:ticket-to-pr <issue の URL>` を実行し、それが commit したら PR の base（ブランチの upstream）を読んで push し、PR を作る。状態を持たず、入力はチケットだけ。Claude のセッション ID はチケット ID から決まる UUID で、activity のリトライでは同じセッションを `--resume` する |
| finish | `finish` | Schedule `paracell-finish`（1 分ごと） | 「PRレビュー中」のカードのうち PR が merged のものを `paracell done` で終え、カードを「マージ済み」にする。merged 以外は何もしない。PR のコメントとレビューは読まない。続けて、「マージ済み」のカードのうち issue が not planned 以外で閉じてから 1 日以内のものも `paracell done` で終える（カードは動かさない） |
| withdraw | `withdraw` | Schedule `paracell-withdraw`（1 分ごと） | 人が「計画中」か「実装対象外」に戻した open な issue を `paracell dequeue` でキューから外す。カードは人が置いた列のまま |
| not-planned | `not-planned` | Schedule `paracell-not-planned`（1 分ごと） | not planned で閉じられた issue を、開始前（カードが「実装中」「PRレビュー中」以外）なら `paracell dequeue`、開始後なら `paracell abandon` で終え、カードを「実装対象外」にする |

どの Schedule も、前の回が動いていればその回を飛ばします。`implement-<ID>` は dispatch の子 workflow として起動しますが、dispatch が終わっても動き続けます（parent close policy が abandon）。同じチケットの `implement-<ID>` が動いているあいだは、ワークフロー ID でもう 1 つは起動しません。

チケットの状態はボードの Status 列で見ます。状態の正本はボードのカードで、Temporal の workflow は状態を持ちません。factory は手順の節目でカードを次の列に置き、すでにその列なら書きません。人がカードを動かしても factory は書き戻さず、動かした先がそのまま状態になります。

| Status | 置く人 | factory が置くとき |
| --- | --- | --- |
| 計画中 | 人 | 置かない（チケットにしない） |
| 実装待ち | 人 | 置かない（factory がここから拾う） |
| キュー済み | factory | enqueue がキューに登録したとき |
| 実装中 | factory | dispatch が開始したとき |
| PRレビュー中 | factory | agent が PR を作ったとき |
| マージ済み | factory または組み込みのワークフロー「Item closed」 | PR が merged になり issue が閉じたとき（「Item closed」がすぐ動かす。off なら finish が `paracell done` で終えてから動かす） |
| 実装対象外 | 人または factory | not planned で閉じられたとき |

`Closes #N` の PR を merge すると issue が閉じ、組み込みのワークフロー「Item closed」がカードをすぐ「マージ済み」に動かします。「Item closed」は on のままでかまいません。finish は「マージ済み」のカードのうち、issue が閉じてから 1 日以内のものを `paracell done` で終えるので、finish より先にカードが動いても Cell とチケットは次の finish で片付きます。

- 「マージ済み」かどうかはボードの列だけで決め、PR が merge されたかは確かめません。人が手で「マージ済み」に動かしたカードも、issue が閉じていれば片付けます。
- issue が open のものと、not planned で閉じたものは、「マージ済み」にあっても片付けません。
- factory は片付けたかどうかを記録しません。`paracell done` はもうないチケットには何もせず成功するので、1 日のあいだは毎回呼びます。1 件の片付けに失敗しても残りを続け、最後に finish のエラーにします。
- 閉じてから 1 日を過ぎたカードは片付けません（`paracell done` を呼ぶ回数がカードの数とともに増え続けないようにするためです）。残っていたら手で `paracell done <ID>` を実行します。

PR が merge されずに閉じられても、カードは「PRレビュー中」に残ります。やめるなら issue を not planned で閉じ、続けるなら PR を開き直すか新しく出します。

動いている `implement-<ID>` は Temporal で一覧できます。

```sh
temporal workflow list --query 'WorkflowType = "implement" AND ExecutionStatus = "Running"'
```

## チケットの ID

1 つのボードに複数のリポジトリの issue を並べられます。factory はボードに並んだ issue をすべて扱い、リポジトリの一覧は設定しません。リポジトリが 1 つだけでも同じ仕組みで動きます。1 枚のチケットが変えるリポジトリは、その issue のあるリポジトリ 1 つです。

- チケットの ID を一意に保つのはボード（チケット管理）の役目です。GitHub Projects のアダプタは、issue の `fullDatabaseId`（GitHub 全体で一意な数。issue がある限り変わらない）を ID にします。factory が ID を作ったり保存したりはしません。
- ID を使うのは paracell のチケット（`paracell queue <ID>`、`.paracell/plans/<ID>.paths`、`paracell start <ID>` など）、`paracell enter <ID>`、Cell のブランチ名の末尾（`<prefix><ID>`）、ワークフローの ID（`implement-<ID>`）です。issue を読み書きするとき（`gh issue … --repo <owner>/<repo> <番号>`）はリポジトリと番号を使います。
- `implement-<ID>` には Temporal の memo `issue` に `<owner>/<repo>#<番号>` を入れます。`temporal workflow list` で issue を見分けるには、JSON で出して memo を読みます。1 つの workflow なら `temporal workflow describe --workflow-id implement-<ID>` の `Memo` にも出ます。

  ```sh
  temporal workflow list --query 'WorkflowType = "implement" AND ExecutionStatus = "Running"' -o json \
    | jq -r '.[] | "\(.execution.workflowId)\t\(.memo.fields.issue)"'
  ```

- issue の `fullDatabaseId` は GraphQL で読めます。

  ```sh
  gh api graphql -f query='query { repository(owner: "<owner>", name: "<repo>") { issue(number: <番号>) { fullDatabaseId } } }'
  ```

- キュー登録の agent には、issue（`<owner>/<repo>#<番号>`）と paracell のチケットの ID を分けて渡し、カードが「キュー済み」「実装中」「PRレビュー中」にあるチケットの ID と issue の対応表も渡します。`paracell planned` の `ISSUE` 列は ID なので、issue の本文に書かれた前のチケットとこの表で突き合わせます。実装の agent には、issue を読み、PR の本文にその issue への参照を書くよう指示します。
- PR は、issue のあるリポジトリの PR から、head のブランチ名がチケットの ID で終わるもの（ID の直前は英数字以外）を探します。implement は open な PR（`gh pr list --repo <owner>/<repo> --state open`）を探し、2 つ以上ならエラーにします。finish は「PRレビュー中」のカードについて merged な PR（`--state merged`）を探し、1 つでもあれば終えます。「マージ済み」のカードは PR を探さずに終えます。

## インストール

[リリース](https://github.com/hgsg11/paracell-factory/releases) から `paracell-factory_<os>_<arch>.tar.gz` を落として展開し、`paracell-factory` を PATH に置きます。Go があれば次でも入ります。

```sh
go install github.com/hgsg11/paracell-factory/cmd/paracell-factory@latest
```

`paracell`、`gh`、`claude`、`temporal` は別に入れて PATH に置きます。`paracell-factory` は `paracell` を PATH から探します。

### 実装の agent

チケットの実装は [paracell](https://github.com/hgsg11/paracell) の ticket-to-pr-lite が担います。実装・検証・観点ごとのレビューを指摘がなくなるまで繰り返し、commit で終わる plugin です。Cell の中の agent は次の順に動きます。

1. issue のリポジトリの worktree に、`cd <worktree>` だけの Bash 呼び出しで移る。
2. worktree に `.claude/ticket-to-pr/` がなければ、何も変えずに止まり、理由を最後の発言で伝える。
3. `/ticket-to-pr-lite:ticket-to-pr <issue の URL>` を実行する。4 回目でも指摘や失敗が残れば commit せずに止まり、残ったものを最後の発言で伝える。
4. commit したら、ブランチの upstream から PR の base を読み、`git push -u origin HEAD` で push し、`gh pr create` で issue を参照する PR を作る。

2 と 3 で止まったときは PR がないので、factory は失敗として記録します（[人が手を入れる](#人が手を入れる)）。そのため次の 2 つが要ります。

- ticket-to-pr-lite の plugin を、worker を動かすユーザーの Claude Code に user 単位（`--scope user`）で入れる。Cell の worktree はチケットごとに作られるので、project 単位では入りません。
- 対象のリポジトリそれぞれに `.claude/ticket-to-pr/` を置く（ticket-to-pr-lite の `install` スキルで置けます）。

agent への指示は shell のコマンドの書き方を縛りません。agent に何を許すかは `paracell-factory.yaml` の `implement.permissionMode`（たとえば `bypassPermissions`）と `disallowedTools` で決めます（[起動する](#起動する) の 2）。

## すぐ使い始める（`paracell-factory init`）

フォークせずに使うなら、`paracell-factory init` でボード、ラベル、設定ファイルをそろえます。

### テンプレートのプロジェクト

`hgsg11` に公開のテンプレート用プロジェクト [hgsg11 の project 3](https://github.com/users/hgsg11/projects/3) を置いています。中身は次のとおりです。

- Status の項目と列: 計画中、実装待ち、キュー済み、実装中、PRレビュー中、マージ済み、実装対象外
- ボードのビューと、組み込みのワークフロー

GitHub Projects の「テンプレートとして登録する」機能は organization 向けですが、公開プロジェクトは `gh project copy` で個人のアカウントにも複製できます。複製されるのは項目（Status の列を含む）、ビュー、組み込みのワークフローです。issue は複製しません。

### `init` を実行する

`gh` にログインし、トークンに `project` の権限を足しておきます（`gh auth refresh -s project`）。パラセルのワークスペース（`paracell.yaml` のあるディレクトリ）で次を実行します。

```sh
paracell-factory init --repo <owner>/<name> [--owner <login>] [--title <title>] [--template <owner>/<番号>]
```

| フラグ | 意味 | 既定値 |
| --- | --- | --- |
| `--repo` | ボードにつなぐリポジトリ。必須 | なし |
| `--owner` | プロジェクトを複製する先のアカウント | `--repo` の owner |
| `--title` | 複製したプロジェクトの名前 | `<リポジトリ名> factory` |
| `--template` | 複製元のテンプレートのプロジェクト | `hgsg11/3` |

`init` は次を順に行います。

1. `paracell.yaml` がなければ、ワークスペースで実行するよう求めるエラーで止まります。`paracell-factory.yaml` がすでにあれば、上書きせずにエラーで止まります。どちらのときも何も作りません。
2. テンプレートのプロジェクトを複製する（`gh project copy <番号> --source-owner <テンプレートの owner> --target-owner <owner> --title <title>`）。
3. 複製したプロジェクトを `--repo` につなぐ（`gh project link`）。`gh project link` はプロジェクトと同じ owner のリポジトリにしかつなげないので、`--owner` を変えるときは注意します。
4. 失敗ラベル `要対応` を `--repo` に作る。すでにあれば何もしません。
5. `paracell-factory.yaml` を書く。プロジェクトの owner と番号のほかは既定値（Status の項目名、列名、`要対応`、`maxImplementing: 3`）です。
6. 作ったプロジェクトの URL と、次にすることを表示する。

途中で失敗したら、それまでに作ったもの（複製したプロジェクト、リンク、ラベル）を表示して止まります。作ったものは消しません。直してからやり直すときは、表示されたものを手で消すか、残したまま `paracell-factory.yaml` を手で書きます。

`init` のあとは、`paracell-factory.yaml` の `implement.permissionMode`、`allowedTools`、`disallowedTools` を足し（[起動する](#起動する) の 2）、worker を起動します（[起動する](#起動する) の 3）。組み込みのワークフロー「Item closed」は on のままでかまいません。on なら merge したカードはすぐ「マージ済み」に動き、finish がその Cell とチケットを片付けます。

列名を変えたいときは、複製したプロジェクトの Status の列と `paracell-factory.yaml` の `tickets.status` を同じ名前に直します。フォークは要りません。

## 起動する

1. Temporal サーバーを起動する。

   ```sh
   temporal server start-dev
   ```

2. `paracell.yaml` の隣に `paracell-factory.yaml` を置く。paracell はこのファイルを読みません。`paracell-factory init` で書いたなら、権限の設定（`implement`）を足します。

   ```yaml
   tickets:
     provider: github              # github のみ
     project:                      # 必須。個人アカウントのボード
       owner: hgsg11
       number: 1
     status:                       # 省略した値は次の既定値
       field: Status
       planning: 計画中
       ready: 実装待ち
       queued: キュー済み
       implementing: 実装中
       inReview: PRレビュー中
       done: マージ済み
       notPlanned: 実装対象外
     failureLabel: 要対応           # 省略時 要対応
   dispatch:
     maxImplementing: 3            # 同時に開始しておくチケットの上限。省略時 3
   implement:
     model: opus                   # claude -p の --model。省略時は claude の既定
     permissionMode: bypassPermissions # claude -p の --permission-mode。省略時は渡さない
     allowedTools:                 # claude -p の --allowedTools。省略時は渡さない
       - "Bash(git *)"
       - "Bash(gh *)"
     disallowedTools:              # claude -p の --disallowedTools。省略時は渡さない
       - "Bash(git push --force *)"
   ```

   `permissionMode`、`allowedTools`、`disallowedTools` は、implement のエージェント（Cell の `claude -p`）に渡す権限です。`-p` には許可を答える人がいないので、ここで許していない、権限の確認が要る操作は通りません。3 つとも書かなければ何も渡さず、エージェントは `gh issue view` や `git` も使えずに PR を作らないまま終わります。`permissionMode` は `acceptEdits`、`auto`、`bypassPermissions`、`manual`、`dontAsk`、`plan` のどれかで、`bypassPermissions` はすべての操作を確認なしで許します。`allowedTools` と `disallowedTools` の書き方は Claude Code の決まりに従い、factory は中身を確かめずにそのまま渡します。queue のエージェントの権限は factory が決めていて、これらの設定では変わりません。

   `tickets.repository` は使わなくなりました。ボードに並んだ issue をすべて扱います。`implement.reviewPollInterval` も使わなくなりました（PR は finish が 1 分ごとに読みます）。どちらも古いファイルに書いてあっても読み込みでエラーにはせず、無視します。

3. パラセルのワークスペース（`paracell.yaml` と `paracell-factory.yaml` のあるプロジェクトのルート）で worker を起動する。ルートは、環境変数 `PARACELL_ROOT` があればそれ、なければ今いるディレクトリです。起動したときにルートに `paracell.yaml` と `paracell-factory.yaml` が両方あるかを確かめ、どちらかがなければワークスペースで起動するよう求めるエラーで止まります。`gh` と Claude Code にはログインしておきます。ボードを読み書きするので、`gh` のトークンに `project` の権限を足します（`gh auth refresh -s project`）。秘密情報は設定ファイルに書きません。

   ```sh
   paracell-factory
   ```

   接続先はフラグ、環境変数、既定値の順に決まります。Ctrl-C か SIGTERM で止まります。ログは `.paracell-factory/logs/` に書きます（[ログ](#ログ)）。

   | フラグ | 環境変数 | 既定値 |
   | --- | --- | --- |
   | `--address` | `TEMPORAL_ADDRESS` | `localhost:7233` |
   | `--namespace` | `TEMPORAL_NAMESPACE` | `default` |
   | `--task-queue` | `PARACELL_FACTORY_TASK_QUEUE` | `paracell-factory` |

   起動すると Schedule `paracell-enqueue`、`paracell-dispatch`、`paracell-finish`、`paracell-withdraw`、`paracell-not-planned` がなければ作ります。すでにある Schedule は書き換えません。

## 人が手を入れる

- 失敗は状態にせず、失敗ラベル（既定 `要対応`）と issue への 1 回のコメントで知らせます。カードは止まった列に残ります。コメントには止まった段階、paracell やスキルが返したエラー、人がすることを書きます。issue を直してラベルを外すと再試行します。ラベルを付けるのは次の 2 つと、実装の agent が失敗したとき（後で書きます。これは再試行しません）だけです。
  - チケットの中身が原因でキューに登録できなかったとき（変更範囲が特定できない、宣言が既存のファイルや plan と矛盾する）。カードは「実装待ち」のままです。
  - `paracell abandon` が失敗したとき。後ろの Plan が依存していて拒否されたときも、ほかのエラーのときも、`paracell abandon` の標準エラーの内容を書きます。`paracell abandon` はリトライしません。ラベルが付いているあいだ not-planned はそのチケットを飛ばし、ラベルが外れると次の回で abandon をやり直します。
- 前提のチケットがまだキューにないときと enqueue の一時的なエラーはラベルを付けず、次の回に再試行します。
- `paracell start` が失敗したとき（前のチケットを待っているときを含む）はラベルを付けず、カードは「キュー済み」に残り、dispatch の次の回にまた試します。`paracell start` はその回の中ではリトライしません。
- Schedule で動く workflow（enqueue、dispatch、finish、withdraw、not-planned）は、あるチケットでエラーになっても次のチケットへ進み、最後にエラーで終わります。次の回がボードを読み直して再試行します。
- `implement-<ID>` の中のエラー（agent の失敗、PR がない、ボードの書き込みの失敗）は Temporal の activity のリトライに任せます。リトライでも失敗すると、その workflow はエラーで終わり（Failed）、カードは「実装中」に、paracell のチケットは開始したまま残ります。agent が失敗したとき（リトライでも失敗したとき）と、agent が PR を作らずに終わったときは、agent の最後の発言を Temporal の失敗メッセージに入れ、失敗ラベルを付けて issue にもコメントします。ボードの書き込みなどほかのエラーではラベルもコメントも付けません。Failed の workflow を定期的に確かめ、エラーと[ログ](#ログ)を読んで原因を直してから、`paracell abandon` とボードのカードで手で片付けます。ラベルが付いているあいだは not-planned もそのチケットを飛ばすので、片付ける前にラベルを外します。

  ```sh
  temporal workflow list --query 'WorkflowType = "implement" AND ExecutionStatus = "Failed"'
  temporal workflow show --workflow-id implement-<ID>
  ```
- issue を not planned で閉じると、どの段階でもカードを「実装対象外」にします。開始前なら `paracell dequeue` で取り消し、実装中・PRレビュー中なら `paracell abandon` で中止します。実装中に動いている agent は、`implement-<ID>` が 1 分以内に止めます。Cell は残すので、片付けは `paracell clean` で行います。

## ログ

factory はワークスペースのルートの `.paracell-factory/logs/` にログを書きます。Cell の中には置かないので、Cell を消してもログは残ります。古いログは消さないので、要らなくなったら手で消します。

```
.paracell-factory/logs/
  events/
    YYYYMMDD.jsonl            ← 全イベント（workflow の開始と終了、activity の呼び出し）
  tickets/
    <ID>/
      implement-<n>.jsonl     ← 実装の agent の出力（stream-json、activity の試行ごと）
```

- イベントは worker の interceptor が `events/YYYYMMDD.jsonl` に書きます。workflow のコードはログを書きません。どの workflow も（enqueue、dispatch、finish、withdraw、not-planned、implement。何もしなかった回も含めて）開始（`workflow started`）と終了（`workflow finished`）を 1 行ずつ書き、activity は試行のたびに 1 行（`activity`）書きます。
- イベントは 1 行 1 件の JSON です。どの行にも時刻（`time`）、イベント名（`event`）、結果（`result`）、workflow ID（`workflow`）が付きます。workflow の行には workflow の種類（`workflowType`）が付き、終了の結果は `completed` か `failed` です。activity の行には activity 名（`activity`）と試行回数（`attempt`）が付き、結果が `completed` なら activity が返した値（`output`）、`failed` ならエラー文（`error`）が付きます。引数にチケットがある行には、さらにチケットの ID（`ticket`）、issue（`issue`）、Claude のセッション ID（`session`）が付きます。
- workflow の行は Temporal の replay-safe なロガーで書くので、履歴の再生中は書かず、同じ行が再生で増えることはありません。worker が落ちて処理をやり直したときは、同じ行が 2 回書かれることがあります。workflow ID の付かない Temporal の SDK の行（worker の起動など）はファイルに書かず、起動したターミナル（標準エラー）にだけ出します。
- チケットごとのディレクトリ `tickets/<ID>/` には実装の agent のログだけを置きます。`claude --output-format stream-json --verbose` の標準出力を、実行中にそのまま `implement-<n>.jsonl` に書きます（成功しても失敗しても）。最後の `result` イベントの本文を agent の最後の発言として、失敗したときの Temporal の失敗メッセージと issue のコメントに使います。
- キュー登録の agent の出力は保存しません。`result` イベントの本文から `RESULT:` 行だけを読みます。結果はその activity の行（`output`）に残ります。
- 秘密情報（トークンなど）は factory からは書きません。agent が出力したものはそのまま残るので、ログを人に渡すときは中身を確かめます。

チケットのイベント（`events/*.jsonl` からそのチケットの行を取り出したもの）と実装の agent のログのパスは次で出します。ワークスペースのルート（`PARACELL_ROOT` か今いるディレクトリ）で動かします。Temporal には接続しません。

```sh
paracell-factory log <ID>
```

## フォークして使う

ボードの列名や Status の名前、失敗ラベル、Temporal の接続先は `paracell-factory.yaml`、フラグ、環境変数で変えられるので、まずはフォークせずにリリースのバイナリで使います。issue へのコメントや agent への指示文、GitHub 以外のボードを使うときは、このリポジトリをフォークして `internal/adapter` の下のアダプタを変えます。ポート（`internal/domain/port`）とワークフローはそのまま使えます。コードのルールは [`.claude/rules/factory.md`](.claude/rules/factory.md) にあります。

リリースは `v*` のタグを打つと GitHub Actions の GoReleaser が作ります。

## 「Done」の列を使っていた factory から移る

完了の列の既定の名前が「Done」から「マージ済み」に変わりました。新しい worker を起動する前に、次のとおり直します。

1. ボードの Status の列「Done」を「マージ済み」に改名する。
2. `paracell-factory.yaml` に `tickets.status.done: Done` があれば `マージ済み` に直す（書いていなければそのままでかまいません）。
3. 組み込みのワークフロー「Item closed」を off にしていたなら、on に戻してかまいません。
4. 新しい worker を起動する。

## `ticket-<ID>` とイベントでつないでいた factory から移る

`ticket-<ID>`、`dispatch-tick` の workflow と、workflow 同士のイベント（signal）はなくなりました。どのチケットを扱っているかは動いている `ticket-<ID>` ではなく、ボードのカードの列で決まります。新しい worker は `ticket-<ID>` と `dispatch-tick` を登録しないので、新しい worker を起動する前に次のとおり入れ替えます。

1. 古い worker を止め、動いている `ticket-<ID>` と `dispatch` を終了させる。カードはそのままでかまいません。新しい worker がボードの列から続きを拾います（「キュー済み」は dispatch が開始し、「PRレビュー中」は finish が PR の merge を見て終えます）。

   ```sh
   temporal workflow terminate --query 'WorkflowType = "ticket" AND ExecutionStatus = "Running"' --reason "move to board-only workflows"
   temporal workflow terminate --workflow-id dispatch --reason "move to board-only workflows"
   ```

2. 「実装中」のカードのうち agent が止まっていたもの（終了させた `ticket-<ID>` の子の `implement-<ID>`）は、`paracell abandon <ID>` と `paracell clean` で片付けてカードを「実装待ち」に戻すか、PR を手で作ってカードを「PRレビュー中」に動かす。
3. 古い Schedule `paracell-dispatch` は `dispatch-tick` を起動するので消す。新しい worker が 30 秒ごとの `paracell-dispatch` を作り直します。

   ```sh
   temporal schedule delete --schedule-id paracell-dispatch
   ```

4. `paracell-factory.yaml` の `implement.reviewPollInterval` は消してよい（残っていても無視します）。
5. 新しい worker を起動する。

## issue の番号を ID にしていた factory から移る

ワークフローの ID が `ticket-<番号>` から `ticket-<ID>` に、paracell のチケットの ID が issue の番号から `fullDatabaseId` に変わりました。ワークフローとアクティビティの引数も変わったので、動いている `ticket-<番号>` は新しい worker で replay できません。新しい worker を起動する前に、次のとおり入れ替えます。

1. 古い worker を動かしたまま、動いている `ticket-<番号>` を一覧する。

   ```sh
   temporal workflow list --query 'WorkflowType = "ticket" AND ExecutionStatus = "Running"'
   ```

2. 終えられるものは終わるのを待ち、待てないものは止める。

   ```sh
   temporal workflow terminate --workflow-id ticket-212 --reason "move to ticket IDs"
   ```

3. paracell に残った番号の ID のチケットを片付ける（`paracell ls` と `paracell planned` で確かめる）。
   - まだ開始していないもの（カードが「キュー済み」）は `paracell dequeue <番号>` でキューから外し、カードを「実装待ち」に戻す。新しい worker が `fullDatabaseId` の ID で取り込み直します。
   - 開始済みのもの（カードが「実装中」か「PRレビュー中」）は、PR が merged なら `paracell done <番号>`、closed なら `paracell abandon <番号>` で手で終え、カードを「マージ済み」か「実装対象外」に動かす。続けたいものは `paracell abandon <番号>` と `paracell clean` で片付けてから、カードを「実装待ち」に戻す。
4. `paracell-factory.yaml` の `tickets.repository` は消してよい（残っていても無視します）。
5. 古い worker を止め、新しい worker を起動する。

## paracell のリポジトリの `factory/` から移る

ファクトリーは paracell のリポジトリの `factory/`（モジュール `github.com/hgsg11/paracell/factory`）から、このリポジトリに移りました。ワークフロー、activity、タスクキュー、ワークフローの型名、activity 名は変わっていないので、動いている `ticket-<issue>` は新しいバイナリでそのまま続けられます。

1. 古い `paracell-factory` を止める。
2. このリポジトリのリリースか `go install github.com/hgsg11/paracell-factory/cmd/paracell-factory@latest` で入れ直す。Nix の `github:hgsg11/paracell#paracell-factory` はなくなりました。
3. 同じワークスペースで起動する。launchd などで常駐させているなら、`WorkingDirectory` をワークスペースにするか、環境変数 `PARACELL_ROOT` を渡す。

## `paracell factory` から移る

ファクトリーは paracell のバイナリの `paracell factory` コマンドから、別のバイナリ `paracell-factory` に移りました。`paracell factory` はなくなり、`paracell help` にも出ません。フラグと環境変数は同じです。

enqueue、dispatch、`ticket-<issue>` のコードと activity の戻り値が変わったので、動いている `ticket-<issue>` は新しい worker で replay できません（nondeterminism で失敗します）。新しい worker を起動する前に、動いている `ticket-<issue>` をなくします。

1. 古い worker（`paracell factory`）を動かしたまま、動いている `ticket-<issue>` を一覧する。

   ```sh
   temporal workflow list --query 'WorkflowType = "ticket" AND ExecutionStatus = "Running"'
   ```

2. 一覧が空になるまで古い worker で終わるのを待つ。待たない場合は、古い worker を止めてから残りを終了させる。

   ```sh
   temporal workflow terminate --query 'WorkflowType = "ticket" AND ExecutionStatus = "Running"' --reason "paracell-factory migration"
   ```

3. 終了させたチケットは人が仕上げる。新しい worker は動いている `ticket-<issue>` だけを扱うので、終了させたチケットは拾い直しません。
   - まだ開始していないもの（カードが「キュー済み」）は、`paracell dequeue <issue>` でキューから外し、カードを「実装待ち」に戻すと、enqueue がもう一度取り込みます。
   - 開始済みのもの（カードが「実装中」か「PRレビュー中」）は、PR が merged なら `paracell done <issue>`、closed なら `paracell abandon <issue>` で手で終え、カードを「マージ済み」か「実装対象外」に動かす。
4. 古い worker を止め、`paracell-factory` を入れて、プロジェクトのルートで起動する。常駐させているなら、launchd などのジョブの `ProgramArguments` を `paracell factory` から `paracell-factory` に置き換える。`paracell-factory` は PATH の `paracell` を呼ぶので、ジョブの PATH に `paracell` を含める。

## 状態を Temporal に持っていた factory から移る

#226 で `ticket-<issue>` は状態を持たなくなり、ボードの Status 列が状態の正本になりました。workflow のコードが変わったので、動いている `ticket-<issue>` は新しい worker で replay できません（nondeterminism で失敗します）。新しい worker を起動する前に、動いている `ticket-<issue>` をなくします。手順は [`paracell factory` から移る](#paracell-factory-から移る) と同じです。namespace に残った Search Attribute `TicketStatus` は使わなくなるだけなので、消さなくてかまいません。

## #212 の factory から移る

#212 の factory からは、チケットの取り方、状態、signal、activity が変わり、動いている `ticket-<issue>` を新しい worker で続けられません（replay が nondeterminism で失敗します）。新しい worker を起動する前に次を行います。

1. 古い worker を止め、動いている `ticket-<issue>` を一覧して終了させ、[`paracell factory` から移る](#paracell-factory-から移る) の 3 のとおり人が仕上げる。`NeedsHuman` の状態と `ticket.retry`・`ticket.abandon` の signal はなくなりました。
2. `paracell-factory.yaml` を新しい形に直す。古いファイルは `field select not found` のような YAML のエラーで拒否されます。
   - `tickets.select` を消す。ボードの「実装待ち」から取ります。
   - `tickets.failedLabel` を `tickets.failureLabel` に改名する。省略すると `要対応` です。
   - `tickets.project.owner` と `tickets.project.number` を足す。Status の名前がボードと違えば `tickets.status` に書く。
3. `gh auth refresh -s project` で `gh` のトークンに `project` の権限を足し、新しい worker を起動する。

## `run.sh` と launchd から移る

1. launchd のジョブを止めて外す（`launchctl bootout gui/$(id -u)/<label>`、`~/Library/LaunchAgents/<label>.plist` を消す）。
2. `run.sh` が選んでいた issue をボードに載せて Status を「実装待ち」にし、`paracell-factory.yaml` の `tickets` にボードを書く。
3. `run.sh` が付けていたキュー登録済み（`paracell-queued`）や失敗（`paracell-failed`）のラベルは、factory では動いている `ticket-<issue>` と `要対応` で見分けるので外してよい。
4. Temporal サーバーを起動し、`paracell-factory` を起動する。常駐させるときは、launchd のジョブの `ProgramArguments` を `paracell-factory` に、`WorkingDirectory` をプロジェクトのルートにする。
5. `run.sh` を消す。
