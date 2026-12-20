// Сборка PDF: node docs/manual/build.js ФАЙЛ.pdf (нужны playwright-core, chromium и pdftotext).
// Два прохода: первый узнаёт номера страниц глав, второй ставит их в содержание.
const {chromium}=require('playwright-core'),{execFileSync}=require('child_process'),path=require('path');
const out=process.argv[2];
(async()=>{const b=await chromium.launch({executablePath:process.env.CHROMIUM||'/usr/bin/chromium'});
const render=async pages=>{const p=await b.newPage();await p.addInitScript(x=>{window.PAGES=x},pages);
await p.goto('file://'+path.join(__dirname,'manual.html'));await p.evaluate(()=>document.fonts.ready);
await p.pdf({path:out,preferCSSPageSize:true,printBackground:true,outline:true,tagged:true});
const t=await p.evaluate(()=>[...document.querySelectorAll('h1[id]')].map(h=>h.textContent));await p.close();return t};
const titles=await render({}),pages={};
const txt=execFileSync('pdftotext',['-layout',out,'-'],{encoding:'utf8',maxBuffer:1e8}).split('\f').map(s=>s.replace(/\s+/g,''));
titles.forEach((t,i)=>{const k=t.replace(/\s+/g,'');const at=txt.findIndex((s,j)=>j>1&&s.startsWith(k));if(at<0)throw Error('не нашёл главу: '+t);pages[i+1]=at+1});
await render(pages);await b.close();console.log(pages)})();
