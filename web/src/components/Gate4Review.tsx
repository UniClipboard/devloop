import { useState } from "react";
import type { DevLoopTask } from "@/data/tasks";

export function Gate4Review({ review: v }: { review: NonNullable<DevLoopTask["gate4"]> }) {
  const [action, setAction] = useState("");
  if (!/^[a-zA-Z0-9-]+\/[a-zA-Z0-9_.-]+$/.test(v.Repo) || !Number.isSafeInteger(v.Issue)) return null;
  const repo = `https://github.com/${v.Repo}`;
  const pr = `${repo}/pull/${v.PR}`;
  const expired = Date.parse(v.Until) <= Date.now();
  const enabled = !expired && !v.Blocker && /^[a-f0-9]{40}$/.test(v.Head) && /^[a-f0-9]{64}$/.test(v.Token);
  const pending = v.Status === "pending";
  const label = {pending:"等待人工审批", external:"已在外部合并，需核对记录", integrating:"等待集成确认", merged:"已确认合并"}[v.Status];
  return <section className="dl-gate4" aria-label="Gate 4">
    <strong>Gate 4 · {label}</strong>
    <div><a href={pr} target="_blank" rel="noreferrer">{v.Repo} #{v.PR} ↗</a>　{v.Level} · {v.Merge} · 第 {v.Generation} 代 · 修订 {v.Revision}</div>
    <code>Head　{v.Head}<br/>Base　{v.Base}</code>
    {v.Commit && /^[a-f0-9]{40}$/.test(v.Commit) && <a href={`${repo}/commit/${v.Commit}`}>合并提交 {v.Commit}</a>}
    {pending && <>
      <div>审批依据　{v.Guards?.join(" · ") || "仓库级别策略"}　{v.MediaRequired && <a href={`${pr}#issue-body`} target="_blank" rel="noreferrer">检查 PR 截图或视频 ↗</a>}</div>
      <div>Gate 3 · {v.Mode}　<a href={`${pr}/checks`}>CI {v.Checks}</a>　人工审批 NOT_RUN</div>
      <details><summary>查看 Gate 2 和 Gate 3 回执</summary>
        {[v.Gate2,v.Gate3].map((digest,i) => <div key={i}>
          <a href={v.BranchEvidence?.[i] ? `${repo}/blob/evidence/${v.Issue}/docs/exec/${v.Issue}/${digest}.json` : pr}>Gate {i+2} · PASS</a> <code>{digest}</code>
        </div>)}
      </details>
    </>}
    {v.Blocker && <div role="alert">{v.Blocker}</div>}
    {pending && <>
      {expired && <div role="alert">租约已过期。请先恢复租约。</div>}
      {v.Delivery === "retry" && <div>通知发送失败。守护进程会重试。</div>}
      <div className="dl-gate4-actions">
        <button disabled={!enabled} onClick={()=>setAction("approve")}>{v.Merge === "manual" ? "批准，保留手动合并" : "批准并压缩合并"}</button>
        <button disabled={!enabled} onClick={()=>setAction("repair")}>请求修改</button>
        <button onClick={()=>setAction("defer")}>稍后处理</button>
      </div>
      {action === "defer" ? <span>已暂缓。此请求仍在待处理列表中。</span> :
        action && enabled ? <div>请以 GitHub 管理员身份在对应仓库运行命令，确认本次决定。
          <pre>devloop --repo {v.Repo} gate4 {v.Issue} {action} {v.Head} {v.Token}</pre>
        </div> : <span>选择操作后，使用 GitHub 管理员账号在终端确认。</span>}
    </>}
  </section>;
}
