import assert from 'node:assert/strict';
import { before, after, test } from 'node:test';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';

const {chromium} = createRequire(import.meta.url)(process.env.DATASCOPE_PLAYWRIGHT || 'playwright');
const organization = {id:'space',name:'运营空间',owner_id:1};
const sources = Array.from({length:14},(_,n)=>({
  id:'src-'+String(n+1).padStart(2,'0'),name:'区域销售 '+String(n+1).padStart(2,'0'),
  organization_id:'space',driver:'sqlite',permissions:['config.read'],tools:[],config:{tables:[]},revision:1,
}));
let server,browser,base;
before(async()=>{
  server=await createServer({root:fileURLToPath(new URL('..',import.meta.url)),server:{host:'127.0.0.1',port:0,strictPort:false},logLevel:'error'});
  await server.listen();
  base='http://127.0.0.1:'+server.httpServer.address().port;
  browser=await chromium.launch({executablePath:process.env.DATASCOPE_CHROMIUM});
});
after(async()=>{await browser?.close();await server?.close();});

async function openWorkspace(t,hash,options={}) {
  const {space=organization,...browserOptions}=options;
  const page=await browser.newPage({viewport:{width:1440,height:900},...browserOptions});
  t.after(()=>page.close());
  await page.route('**/ds/api/**',async route=>{
    const request=route.request(),path=new URL(request.url()).pathname;
    let result=[];
    if(path==='/ds/api/auth/me') result={id:1,username:'test',name:'测试管理员',system_admin:true};
    else if(path==='/ds/api/databases') result=sources;
    else if(path.startsWith('/ds/api/databases/')) result=sources.find(s=>path==='/ds/api/databases/'+s.id) || [];
    else if(path==='/ds/api/management/call') {
      const {action,arguments:args}=request.postDataJSON();
      if(action==='list_organizations') result=[space];
      if(action==='organization_settings') result={members:[],sources:[],permissions:[],business_accounts:[],space_authentication:{mode:'NONE'},mcp_endpoint:'/mcp'};
      if(action==='get_database') result=sources.find(s=>s.id===args.database_id);
      if(action==='get_auth_config') result={providers:[],policies:[],bindings:[]};
      if(action==='platform_directory') result={organizations:[organization],sources};
      if(action==='platform_dashboard') result={teams:1,personal:0,sources:14,checked:13,failed:1,
        as_of:'2026-12-09T08:00:00Z',start:'2026-12-08T08:00:00Z',
        activity:{users:6,success:12,failed:1,trend:Array.from({length:24},(_,i)=>i%6)},
        issues:[{kind:'source',source:sources[0]}]};
    }
    await route.fulfill({json:result});
  });
  await page.goto(base+'/#/'+hash);
  return page;
}

test('database upload exposes one picker and lists the selected files',async t=>{
  const page=await openWorkspace(t,'database?organization=space&database=src-01');
  await page.getByRole('combobox',{name:'切换数据库'}).click();
  await page.locator('.ant-select-dropdown:visible').getByText('新增数据库',{exact:true}).click();
  const dialog=page.getByRole('dialog',{name:/新增数据库/});
  await dialog.getByLabel('创建方式',{exact:true}).click();
  await page.locator('.ant-select-dropdown:visible').getByText('上传文件',{exact:true}).click();
  const button=dialog.getByRole('button').filter({hasText:'选择数据文件'});
  await button.waitFor();
  assert.equal(await dialog.locator('input[type=file]:visible').count(),0);
  const [chooser]=await Promise.all([page.waitForEvent('filechooser'),button.click()]);
  await chooser.setFiles(['first.csv','second.tsv'].map(name=>({name,mimeType:'text/plain',buffer:Buffer.from('id\n1')})));
  const status=dialog.getByRole('status');
  await status.getByText(/first\.csv.*second\.tsv/).waitFor();
  await dialog.getByRole('button',{name:'预览并编辑导入结构'}).waitFor();
});

test('release package picker follows the interface language and accepts a corrected file with the same name',async t=>{
  const page=await openWorkspace(t,'database-configuration?organization=space&database=src-01',{locale:'en-US'});
  await page.route('**/ds/api/management/release',route=>route.fulfill({json:{changes:[],issues:[],applied:false}}));
  for (const en of [false,true]) {
    if (en) {
      await page.evaluate(()=>localStorage.setItem('datascope-language','en'));
      await page.reload();
    }
    await page.getByRole('button',{name:en?'Configuration release':'配置发布',exact:true}).click();
    const dialog=page.getByRole('dialog');
    await dialog.getByRole('tab',{name:en?'Import and publish':'导入并发布'}).click();
    const button=dialog.getByRole('button',{name:en?'Choose package':'选择配置包'});
    await dialog.getByRole('status').getByText(en?'No file selected':'尚未选择文件').waitFor();
    assert.equal(await dialog.locator('input[type=file]:visible').count(),0);
    for (const contents of ['{','{"version":1,"source":"dev","revision":1}']) {
      const chooser=page.waitForEvent('filechooser');
      await button.focus();
      await button.press('Enter');
      await (await chooser).setFiles({name:'release.json',mimeType:'application/json',buffer:Buffer.from(contents)});
      await dialog.getByRole('status').getByText('release.json').waitFor();
      if(contents==='{') await dialog.getByText(en?'This file is not a valid JSON package.':'文件不是有效的 JSON 配置包').waitFor();
      else await dialog.getByText(/dev \(r1\)/).waitFor();
    }
  }
});

test('return to the same workspace asset, filter and page',async t=>{
  const page=await openWorkspace(t,'workspace?organization=space&database=src-01');
  const search=page.getByRole('textbox',{name:'搜索资产名称'});
  await search.fill('区域销售');
  await page.locator('.ws-assets .ant-pagination-item-2').click();
  const row=page.locator('[data-return-id="src-13"]');
  await row.getByRole('button').click();
  await page.waitForURL(/query-workbench/);
  await page.goBack();
  await row.waitFor({timeout:8000}).catch(async err=>{throw new Error(page.url()+'\n'+await page.locator('body').innerText(),{cause:err});});
  assert.equal(await search.inputValue(),'区域销售');
  assert.equal(await row.evaluate(el=>el.contains(document.activeElement)),true);
});

test('mobile workspace navigation and failed checks lead to the selected database',async t=>{
  const page=await openWorkspace(t,'workspace?organization=space&database=src-01',{viewport:{width:390,height:844}});
  const menu=page.getByRole('button',{name:'工作区导航'});
  await menu.click();
  const drawer=page.getByRole('dialog',{name:'工作区导航'});
  await drawer.getByRole('menuitem',{name:'空间设置'}).click();
  await page.waitForURL(/space-settings/);
  await menu.click();
  await drawer.getByRole('menuitem',{name:'空间工作台'}).click();
  await page.locator('.ws-assets').first().waitFor();
  assert.equal(await page.getByRole('button',{name:/筛选检查失败/}).count(),0);
  await page.route('**/ds/api/databases',route=>route.fulfill({json:sources.map((db,i)=>i===10
    ? {...db,last_check:{failed:true,at:'2026-12-09T08:00:00Z'}} : db)}));
  await page.getByRole('button',{name:/刷新/}).click();
  const search=page.getByRole('textbox',{name:'搜索资产名称'});
  await search.fill('区域销售 01');
  await page.getByRole('button',{name:'筛选检查失败的数据源（1）'}).press('Enter');
  const row=page.locator('.ws-assets tr[data-return-id]');
  await row.getByRole('button',{name:'排查连接'}).waitFor();
  assert.equal(await row.count(),1);
  assert.equal(await search.inputValue(),'');
  assert.equal(await page.evaluate(()=>document.activeElement?.tagName),'H2');
  for (const selector of ['.workspace-selectors','.ws-assets .ant-table-content']) {
    assert.ok(await page.locator(selector).first().evaluate(el=>el.scrollWidth<=el.clientWidth+1),selector);
  }
  await row.getByRole('button',{name:'排查连接'}).click();
  await page.waitForURL(/database-configuration.*database=src-11/);
  await page.goBack();
  await row.getByRole('button',{name:'排查连接'}).waitFor();
  assert.equal(await row.count(),1);
  await page.evaluate(()=>localStorage.setItem('datascope-theme','dark'));
  await page.reload();
  await page.locator('.ws-banner').waitFor();
  assert.match(await page.locator('body').evaluate(el=>getComputedStyle(el).backgroundImage),/background-dark/);
  assert.equal(await page.locator('.app-content').evaluate(el=>getComputedStyle(el).backgroundColor),'rgba(0, 0, 0, 0)');
});

test('platform directory return restores its source category and opener',async t=>{
  const page=await openWorkspace(t,'platform/directory');
  await page.locator('.directory-category.sources').click();
  await page.locator('.directory-toolbar input').fill('13');
  const card=page.locator('.directory-card[data-return-id="src-13"]');
  await card.click();
  await page.getByRole('button',{name:'平台管理控制台',exact:true}).click();
  await card.waitFor();
  assert.equal(await page.locator('.directory-toolbar input').inputValue(),'13');
  assert.equal(await card.evaluate(el=>el===document.activeElement),true);
});

test('dashboard prioritizes exceptions on desktop and stacks readable panels on mobile',async t=>{
  const page=await openWorkspace(t,'platform',{viewport:{width:1680,height:950}});
  const issues=page.locator('.platform-priority'),trend=page.locator('.platform-activity');
  await issues.getByText('数据源连续检查失败').waitFor();
  const left=await issues.boundingBox(),right=await trend.boundingBox();
  assert(right.x >= left.x+left.width-1);
  assert.equal(await issues.evaluate(el=>getComputedStyle(el).backdropFilter),'none');
  await page.setViewportSize({width:390,height:844});
  await page.evaluate(()=>localStorage.setItem('datascope-theme','system'));
  await page.reload();
  await page.emulateMedia({colorScheme:'dark',reducedMotion:'reduce'});
  await page.locator('html[data-theme="dark"]').waitFor();
  await issues.getByText('数据源连续检查失败').waitFor();
  const top=await issues.boundingBox(),bottom=await trend.boundingBox();
  assert(bottom.y >= top.y+top.height-1);
  assert(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth));
});

test('reduced-motion tour provides direct chapter navigation and returns to its opener',async t=>{
  const page=await openWorkspace(t,'workspace?organization=space&database=src-01',{viewport:{width:390,height:844},reducedMotion:'reduce',colorScheme:'dark'});
  const opener=page.getByRole('button',{name:'了解 DataScope 工作流程'});
  const chat=page.getByRole('button',{name:'问助手'});
  await chat.hover();
  assert.equal(await chat.evaluate(el=>getComputedStyle(el).animationName),'none');
  await opener.click();
  const frame=page.frameLocator('.workspace-tour-dialog iframe');
  await frame.locator('#nextChapter').click();
  await frame.locator('#location').getByText('查询配置').waitFor();
  await frame.locator('#prevChapter').click();
  await frame.locator('#location').getByText('新增数据库').waitFor();
  await frame.locator('#menu summary').click();
  assert.equal(await frame.locator('#play').isVisible(),false);
  await page.getByRole('button',{name:'退出导览'}).click();
  assert.equal(await page.locator('.workspace-tour-dialog').count(),0);
  assert.equal(await page.getByRole('button',{name:'系统导览',exact:true}).evaluate(el=>el===document.activeElement),true);
});

test('assistant entries adapt to width and explain a non-member’s personal space restriction',async t=>{
  const page=await openWorkspace(t,'workspace?organization=space&database=src-01',{
    space:{...organization,personal:true,owner_id:2,is_member:false},
  });
  const chat=page.getByRole('button',{name:'问小君',exact:true}),desktop=page.getByRole('button',{name:'问CuteJ',exact:true});
  page.setDefaultTimeout(7000);
  await desktop.waitFor();
  assert(await chat.isEnabled());
  assert(await desktop.isDisabled());
  await desktop.focus();
  await page.getByRole('tooltip').filter({hasText:'其他用户的个人空间'}).waitFor();
  await page.setViewportSize({width:390,height:844});
  await page.getByRole('button',{name:'问助手'}).click();
  assert(!await desktop.isVisible());
  assert(await page.getByRole('menuitem',{name:/问CuteJ.*其他用户的个人空间/}).isDisabled());
  assert(await page.getByRole('menuitem',{name:/问小君.*在网页中/}).isEnabled());
});

test('narrow-screen CuteJ selection explains a membership change reported by the server',async t=>{
  const page=await openWorkspace(t,'workspace?organization=space&database=src-01',{
    viewport:{width:390,height:844},space:{...organization,is_member:true},
  });
  page.setDefaultTimeout(7000);
  await page.route('**/ds/api/management/call',route=>
    route.request().postDataJSON().action==='space_cutej_connector'
      ? route.fulfill({status:403,json:{error:'无权执行此操作'}}) : route.fallback());
  await page.getByRole('button',{name:'问助手'}).click();
  await page.getByRole('menuitem',{name:/问CuteJ.*桌面端/}).click();
  await page.getByRole('dialog',{name:'问CuteJ'}).getByRole('alert').filter({hasText:'请联系空间所有者添加你'}).waitFor();
});
