import type { Kind } from './BI';

export function fieldLabels(kind: Kind) {
  switch (kind) {
    case 'line': return {group:'横轴', value:'纵轴', series:'拆分折线'};
    case 'chart': return {group:'类别', value:'数值', series:'拆分柱组'};
    case 'pivot': return {group:'行', value:'数值', series:'列'};
    case 'pie': return {group:'扇区类别', value:'扇区大小', series:''};
    case 'ranking': return {group:'排名对象', value:'排名数值', series:''};
    case 'summary': return {group:'汇总对象', value:'汇总值', series:''};
    default: return {group:'', value:'显示数值', series:''};
  }
}

export const calculationNames:Record<string,string> = {
  count:'记录计数', distinct:'去重计数', sum:'合计', avg:'平均值', min:'最小值', max:'最大值',
};
