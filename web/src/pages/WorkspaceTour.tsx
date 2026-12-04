import { useRef, useState } from 'react';
import { Drawer, Button } from 'antd';
import { usePreferences } from '../ui/preferences';

const chapters = [
 ['数据接入','把销售订单接入空间','连接订单数据库，或导入工作簿。每条订单保留区域和金额，供后续查询使用。'],
 ['权限规则','只看获授权的订单','切换到华东团队的业务身份。行过滤规则保留两笔华东订单，其他区域的记录逐渐移出。'],
 ['查询使用','用订单回答经营问题','在查询工作台汇总可见订单。华东团队的两笔销售额分别为 3,200 元和 5,400 元，合计 8,600 元。'],
];
const orders = [['华东','3,200'],['华北','1,800'],['华南','2,600'],['华东','5,400']];
const clamp=(n:number)=>Math.max(0,Math.min(1,n));

export default function WorkspaceTour({close}:{close:()=>void}) {
 const {t,language}=usePreferences();
 const scroller=useRef<HTMLDivElement>(null);
 const [progress,setProgress]=useState(0);
 const chapter=Math.min(2,Math.floor(progress*3));
 const reduced=window.matchMedia('(prefers-reduced-motion: reduce)').matches;
 const step=reduced ? 1 : clamp(progress*3-chapter);
 function jump(index:number){
  const node=scroller.current;
  if(node)node.scrollTo({top:(node.scrollHeight-node.clientHeight)*(index+.5)/3,behavior:reduced?'instant':'smooth'});
 }
 return <Drawer open title={t('系统导览')} size="min(720px, 100vw)" onClose={close} styles={{body:{padding:0,overflow:'hidden'}}}>
  <div className="ws-tour" ref={scroller} tabIndex={0} aria-label={t('滚动浏览订单示例')} onScroll={e=>{const n=e.currentTarget;setProgress(clamp(n.scrollTop/Math.max(1,n.scrollHeight-n.clientHeight)))}}>
   <div className="ws-tour-stage">
    <div className="ws-tour-header"><span>{t('销售订单 · 示例')}</span><span>0{chapter+1} / 03</span></div>
    <nav aria-label={t('系统导览')}>{chapters.map(([label],i)=><Button key={label} aria-current={i===chapter?'step':undefined} onClick={()=>jump(i)}>{t(label)}</Button>)}</nav>
    <h2>{t(chapters[chapter][1])}</h2><p>{t(chapters[chapter][2])}</p>
    <svg viewBox="0 0 440 240" aria-hidden="true">
     <g opacity={chapter===2?1-clamp(step*5):1}>
      {orders.map(([region,value],i)=>{
       const enter=chapter===0?clamp(.42+step*1.7-i*.14):1;
       const hidden=region==='华东'?0:chapter===1?clamp(step*1.6):chapter===2?1:0;
       return <g key={i} transform={`translate(${18-120*(1-enter)+90*hidden} ${12+i*55})`} opacity={enter*(1-hidden)}>
        <rect width="214" height="43" rx="6" fill="#234f54"/><text x="13" y="28">{t(region)}</text><text x="198" y="28" textAnchor="end">¥ {value}</text>
       </g>;
      })}
      {chapter===1&&<g opacity={clamp(.25+step*4)}><path d="M260 14v204" stroke="#c5edb4" strokeDasharray="4 6"/><text x="275" y="117">{t('区域 = 华东')}</text></g>}
     </g>
     {chapter===2&&<g opacity={clamp(step*5)}><text x="24" y="32">{t('累计销售额')}</text><text x="24" y="76" style={{fontSize:36}}>¥ {Math.round(clamp(step*1.4)*8600).toLocaleString(language)}</text>
      {[3200,8600].map((v,i)=>{const h=v/80*clamp(step*2.4-i*.6);return <g key={v}><rect x={55+i*175} y={198-h} width="102" height={h} rx="4" fill={i?'#bfeca7':'#78bcb2'}/><text x={106+i*175} y="224" textAnchor="middle">{t(i?'第二笔计入后':'第一笔')}</text></g>})}</g>}
    </svg>
    <div className="ws-tour-progress"><i style={{transform:`scaleX(${progress})`}}/></div>
    <small>{t('上下滚动或选择章节')}</small>
   </div><div className="ws-tour-travel" aria-hidden="true"/>
  </div>
 </Drawer>;
}
