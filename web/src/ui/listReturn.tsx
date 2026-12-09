import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from 'react';

type Bookmark<T> = { filters:T; id:string; top:number };
const ListReturns = createContext<Map<string, Bookmark<unknown>> | null>(null);

// List positions belong to this login, not to the device or a shared URL.
export function ListReturnProvider({children}:{children:ReactNode}) {
  const [memory] = useState(() => new Map<string, Bookmark<unknown>>());
  return <ListReturns.Provider value={memory}>{children}</ListReturns.Provider>;
}

export function useListReturn<T>(key:string) {
  const memory = useContext(ListReturns)!;
  const [initial] = useState(() => memory.get(key) as Bookmark<T> | undefined);
  const pending = useRef(initial);
  const root = useRef<HTMLElement | null>(null);
  const selector = (id:string) => '[data-return-id="' + CSS.escape(id) + '"]';
  function remember(id:string, filters:T) {
    const row = root.current?.querySelector<HTMLElement>(selector(id));
    if (row) memory.set(key,{filters,id,top:row.getBoundingClientRect().top});
  }
  useLayoutEffect(() => {
    const saved = pending.current;
    if (!saved) return;
    const row = root.current?.querySelector<HTMLElement>(selector(saved.id));
    if (!row) return; // A paginated or asynchronous directory may still be loading.
    pending.current = undefined;
    const control = row.matches('button') ? row : row.querySelector<HTMLElement>('button:not(:disabled)');
    control?.focus({preventScroll:true});
    row.scrollIntoView({block:'nearest',inline:'nearest',behavior:'instant'});
    let parent = row.parentElement;
    while (parent && !(parent.scrollHeight > parent.clientHeight && /auto|scroll/.test(getComputedStyle(parent).overflowY))) parent = parent.parentElement;
    (parent || document.scrollingElement)?.scrollBy({top:row.getBoundingClientRect().top - saved.top,behavior:'instant'});
  });
  useLayoutEffect(() => {
    if (initial && memory.get(key) === initial) memory.delete(key);
    const cancel = () => { pending.current = undefined; };
    for (const event of ['pointerdown','wheel','keydown']) window.addEventListener(event,cancel,{passive:true});
    return () => { for (const event of ['pointerdown','wheel','keydown']) window.removeEventListener(event,cancel); };
  }, [initial, key, memory]);
  return {root, initial:initial?.filters, remember};
}
