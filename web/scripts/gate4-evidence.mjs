// Render the real component from the offline replay, without a GitHub session.
import {build} from "esbuild";
import {readFileSync, writeFileSync} from "node:fs";
import {resolve} from "node:path";

const dir = resolve(process.argv[2]);
const review = JSON.parse(readFileSync(resolve(dir, "pending.json"), "utf8"));
const result = await build({
  stdin: {loader: "tsx", resolveDir: process.cwd(), contents: `
    import {createRoot} from "react-dom/client";
    import {flushSync} from "react-dom";
    import {Gate4Review} from "./src/components/Gate4Review";
    const v = ${JSON.stringify(review)};
    const root = createRoot(document.getElementById("root"));
    flushSync(()=>root.render(<Gate4Review review={v}/>));
    const buttons = document.querySelectorAll("button");
    if(buttons.length !== 3 || buttons[0].disabled) throw Error("missing decision");
    flushSync(()=>buttons[2].click());
    if(!document.body.innerText.includes("已暂缓")) throw Error("defer failed");
    flushSync(()=>buttons[1].click());
    if(!document.querySelector("pre").innerText.endsWith("repair "+v.Head+" "+v.Token)) throw Error("wrong repair");
    flushSync(()=>buttons[0].click());
    if(!document.querySelector("pre").innerText.endsWith("approve "+v.Head+" "+v.Token)) throw Error("wrong approval");
    document.body.dataset.result="passed";
  `}, bundle:true,write:false,jsx:"automatic",minify:true,
});
const css = readFileSync("src/styles.css","utf8");
writeFileSync(resolve(dir,"review.html"),`<!doctype html><meta charset="utf-8"><style>${css} body{padding:32px}#root{max-width:800px;margin:auto}</style><div id="root"></div><script>${result.outputFiles[0].text.replaceAll("</script", "<\\/script")}</script>`);
