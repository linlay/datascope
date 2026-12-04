import { useRef, useState } from 'react';
import { Button, Drawer } from 'antd';
import { ApiOutlined, BookOutlined, CodeOutlined, DatabaseOutlined, DesktopOutlined, FileExcelOutlined, FilterOutlined, RobotOutlined } from '@ant-design/icons';
import { useI18n } from '../ui/preferences';

const chapters = [
 {label:'数据接入',page:'新增数据库',title:'连接关系库，或导入本地 Excel',body:'在「新增数据库」选择连接方式。已有关系库可填写连接信息并测试连接；本地 .xlsx 可通过「上传文件」导入，随后在「表数据」查看工作簿。',icon:<DatabaseOutlined/>},
 {label:'查询',page:'查询配置',title:'决定业务用户能查到什么',body:'选择数据表和开放字段，为敏感字段设置脱敏，按业务身份配置行过滤。在查询工作台验证配置后的结果。',icon:<FilterOutlined/>},
 {label:'动作',page:'动作配置',title:'把业务操作定义为动作',body:'为动作填写用途、参数和执行脚本，例如根据订单编号更新备注。需要写库时先配置写连接，按需设置执行确认，再测试并发布。',icon:<CodeOutlined/>},
 {label:'知识',page:'知识配置',title:'让团队沿用同一套指标口径',body:'将术语、计算口径或查询示例保存为知识条目。发布后可在知识工作台检索；启用知识工具后，助手也能读取授权内容。',icon:<BookOutlined/>},
 {label:'视图',page:'视图配置',title:'为查询结果制作业务视图',body:'从模板创建 HTML 视图，用模拟数据检查布局，再以业务身份预览可见记录。发布后可将它设为 MCP 查询的展示推荐。',icon:<DesktopOutlined/>},
 {label:'MCP',page:'MCP 配置',title:'选择空间连接器可以调用的工具',body:'为当前库启用 MCP，选择表目录、表结构和查询工具。动作、知识和视图各有能力开关；空间连接器按认证身份及数据库授权提供工具。',icon:<ApiOutlined/>},
 {label:'小君AI问',page:'去小君AI问',title:'带着当前空间去小君提问',body:'点击「去小君AI问」后，系统准备当前空间的连接器，按提示完成所需授权并进入聊天。可以先询问可见的数据表，再追问业务口径。',icon:<RobotOutlined/>},
];

function FeaturePreview({index}:{index:number}){
 const t=useI18n();
 const windows=[
  <div className="tour-pair"><div><DatabaseOutlined/><b>{t('配置数据库连接')}</b><code>PostgreSQL · MySQL</code><span>{t('测试连接')}</span></div><div><FileExcelOutlined/><b>{t('上传文件')}</b><code>orders.xlsx</code><span>{t('表数据')} → SQLite</span></div></div>,
  <div className="tour-split"><aside><b>{t('数据表')}</b><code>▸ orders</code></aside><div><b>{t('字段')}</b><dl><dt>order_id</dt><dd>{t('可见')}</dd><dt>phone</dt><dd>138****1234</dd></dl><small>{t('行过滤')} · region = East</small></div></div>,
  <div className="tour-split"><aside><b>{t('动作')}</b><code>update_note</code></aside><div><b>{t('参数')}</b><code>order_id · integer<br/>note · string</code><pre>function run(args, ctx) {'{ … }'}</pre></div></div>,
  <div className="tour-split"><aside><b>{t('知识条目')}</b><span>{t('净销售额')}</span></aside><div><small>{t('已发布')}</small><h4>{t('净销售额')}</h4><p>{t('订单金额合计减去退款金额。')}</p></div></div>,
  <div className="tour-split"><aside><b>HTML</b><code>&lt;section&gt;<br/>　&lt;table&gt;<br/>　…</code></aside><div><small>{t('模拟数据预览')}</small><h4>{t('订单概览')}</h4><dl><dt>#1001</dt><dd>¥ 320</dd><dt>#1002</dt><dd>¥ 540</dd></dl></div></div>,
  <div className="tour-tools">{['list_tables','describe_table','query'].map(tool=><div key={tool}><code>{tool}</code><span aria-hidden="true">✓</span></div>)}</div>,
  <div className="tour-chat"><p>{t('我能查询哪些订单表？')}</p><div><RobotOutlined/> <code>list_tables</code></div><p>{t('可见表')} · orders</p></div>,
 ];
 return <figure className="tour-window"><figcaption>{chapters[index].icon} {t(chapters[index].page)} <small>{t('界面示意')}</small></figcaption>{windows[index]}</figure>;
}

export default function WorkspaceTour({close,openChat}:{close:()=>void;openChat?:()=>void}){
 const t=useI18n(),scroll=useRef<HTMLDivElement>(null);
 const [active,setActive]=useState(0);
 function jump(i:number){
  const root=scroll.current,section=root?.children[i] as HTMLElement|undefined;
  if(root&&section)root.scrollTo({top:section.offsetTop,behavior:matchMedia('(prefers-reduced-motion: reduce)').matches?'instant':'smooth'});
 }
 return <Drawer open title={t('系统导览')} size="min(760px, 100vw)" onClose={close} styles={{body:{padding:0,overflow:'hidden'}}}>
  <div className="ws-tour"><nav aria-label={t('系统导览')}>{chapters.map((c,i)=><button key={c.label} aria-current={active===i?'step':undefined} onClick={()=>jump(i)}>{t(c.label)}</button>)}</nav>
   <div className="tour-scroll" ref={scroll} tabIndex={0} aria-label={t('系统导览')} onScroll={e=>{
    const root=e.currentTarget,point=root.scrollTop+root.clientHeight*.45;
    const next=Array.from(root.children).findIndex(el=>(el as HTMLElement).offsetTop>point);
    setActive(next===-1?chapters.length-1:Math.max(0,next-1));
   }}>
    {chapters.map((c,i)=><section key={c.label} className={'tour-chapter'+(i===active?' current':'')}>
     <small>{String(i+1).padStart(2,'0')} / 07　{t(c.page)}</small><h2>{t(c.title)}</h2><p>{t(c.body)}</p>
     <FeaturePreview index={i}/>
     {i===chapters.length-1&&openChat&&<Button type="primary" icon={<RobotOutlined/>} onClick={()=>{close();openChat()}}>{t('去小君AI问')} →</Button>}
    </section>)}
   </div></div>
 </Drawer>
}
