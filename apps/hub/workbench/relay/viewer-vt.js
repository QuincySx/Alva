/* Accompanying libghostty-vt 1.1.0 Wasm module
MIT License

Copyright (c) 2024 Mitchell Hashimoto, Ghostty contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
*/
"use strict";

// Same pinned, import-free libghostty-vt 1.1.0 ABI as platform/system/ghosttyvt.
// Only the compiled module is shared. Each observation gets fresh memory.
const RelayVT = (() => {
  let module;
  const decoder = new TextDecoder("utf-8", {fatal:true,ignoreBOM:true});
  async function open() {
    if (!module) {
      const controller=new AbortController();
      const timer=setTimeout(()=>controller.abort(),8000);
      const response = await fetch("/ghostty-vt-88a0576b.wasm", {signal:controller.signal,credentials:"omit",redirect:"error"});
      if (!response.ok) throw new Error();
      const bytes = await response.arrayBuffer();
      clearTimeout(timer);
      const digest = new Uint8Array(await crypto.subtle.digest("SHA-256",bytes));
      if (Array.from(digest,x=>x.toString(16).padStart(2,"0")).join("") !==
          "88a0576be140e0e2202b8308973f72dc4a218a0802f3223593fadcb816a2101b") throw new Error();
      module = await WebAssembly.compile(bytes);
    }
    const g = new WebAssembly.Instance(module,{}).exports;
    const base = g.ghostty_wasm_alloc(2048+65536);
    if (!base) throw new Error();
    const input = base+2048, colors=base+80;
    let mem, term, render, iter, cells, cols, rows;
    function refresh() {
      if (!mem || mem.buffer!==g.memory.buffer) {
        if (g.memory.buffer.byteLength>64<<20) throw new Error();
        mem=new DataView(g.memory.buffer);
      }
    }
    refresh();
    function check(status) {
      if (status!==0) throw new Error();
      refresh();
    }
    const u8=p=>mem.getUint8(p), u16=p=>mem.getUint16(p,true), u32=p=>mem.getUint32(p,true);
    const set=(p,v)=>mem.setUint32(p,v,true);
    function resize(w,h) {
      if (!w || !h || w>1024 || h>512 || w*h>196608) throw new Error();
      cols=w;rows=h;
      if (term) return check(g.ghostty_terminal_resize(term,w,h,0,0));
      check(g.ghostty_terminal_new(0,base,w,h));
      check(g.ghostty_render_state_new(0,base+4));
      check(g.ghostty_render_state_row_iterator_new(0,base+8));
      check(g.ghostty_render_state_row_cells_new(0,base+12));
      term=u32(base);render=u32(base+4);iter=u32(base+8);cells=u32(base+12);
      if (!term || !render || !iter || !cells) throw new Error();
      set(input,0);set(input+4,0);
      const status=g.ghostty_terminal_set(term,16,input);
      if (status!==-8) check(status);
      set(input,2027|(1<<16));
      check(g.ghostty_terminal_set(term,34,input));
    }
    function feed(data) {
      if (!term) throw new Error();
      for(let i=0;i<data.length;i+=65536) {
        const part=data.subarray(i,i+65536);
        new Uint8Array(mem.buffer,input,part.length).set(part);
        g.ghostty_terminal_vt_write(term,input,part.length);
        refresh();
      }
    }
    function mode(id) {
      set(input,id);
      check(g.ghostty_terminal_get(term,37,input));
      return !!u8(input+2);
    }
    const rgb=p=>(u8(p)<<16)|(u8(p+1)<<8)|u8(p+2);
    const palette=n=>rgb(colors+14+3*n);
    const color=p=>u8(p)===1?palette(u8(p+1)):u8(p)===2?rgb(p+1):-1;
    function cluster(x) {
      set(base+864,base+880);set(base+868,1024);
      check(g.ghostty_render_state_row_cells_select(cells,x));
      check(g.ghostty_render_state_row_cells_get(cells,9,base+864));
      const n=u32(base+872);
      if(n>1024) throw new Error();
      return decoder.decode(new Uint8Array(mem.buffer,base+880,n));
    }
    function row() {
      check(g.ghostty_render_state_row_get(iter,5,base+16));
      check(g.ghostty_render_state_row_get(iter,3,base+12));
      if(u32(base+20)!==cols) throw new Error();
      let p=u32(base+16), last=-1, fg=-1,bg=-1,style=0,merge=false,line="";
      const runs=[];
      for(let x=0;x<cols;x++,p+=8) {
        const lo=u32(p),hi=u32(p+4),wide=hi>>>10&3;
        if(wide>=2) continue;
        const id=lo>>>26|(hi&1023)<<6, tag=lo&3, width=wide+1;
        if(last!==id) {
          last=id;fg=bg=-1;style=0;
          if(id) {
            check(g.ghostty_render_state_row_cells_select(cells,x));
            check(g.ghostty_render_state_row_cells_get(cells,2,base+32));
            fg=color(base+32);bg=color(base+36);style=u16(base+44);
            if(style&16) [fg,bg]=[bg<0?rgb(colors+4):bg,fg<0?rgb(colors+7):fg];
          }
        }
        const BG=tag===2?palette(lo>>>2&255):tag===3?
          ((lo>>>2&255)<<16)|((lo>>>10&255)<<8)|(lo>>>18&255):bg;
        let glyph=tag===1?cluster(x):tag===0?String.fromCodePoint((lo>>>2&0x1fffff)||32):" ";
        if(style&32 || /[\p{Cc}\p{Bidi_Control}]/u.test(glyph)) glyph=" ".repeat(width);
        const ascii=width===1 && glyph.length===1 && glyph.charCodeAt(0)<128;
        const prev=runs.at(-1);
        // Match the Go binding by visible attributes. Different style IDs
        // can resolve to the same foreground, background and decorations.
        if(merge && ascii && prev.BG===BG && prev.FG===fg && prev.X+prev.Width===x &&
            prev.Bold===!!(style&1) && prev.Italic===!!(style&2) &&
            prev.Strike===!!(style&64) && prev.Underline===!!(style&0x700)) {
          prev.Text+=glyph;prev.Width++;
        } else runs.push({X:x,Width:width,Text:glyph,FG:fg,BG,Bold:!!(style&1),
          Italic:!!(style&2),Strike:!!(style&64),Underline:!!(style&0x700)});
        merge=ascii;line+=glyph;
      }
      const tail=runs.at(-1);
      if(tail && tail.BG<0 && !tail.Underline && !tail.Strike) {
        const text=tail.Text.replace(/ +$/,"");
        tail.Width-=tail.Text.length-text.length;tail.Text=text;
        if(!text) runs.pop();
      }
      return [line.replace(/ +$/,""),runs];
    }
    function screen() {
      check(g.ghostty_render_state_update(render,term));
      const ApplicationCursor=mode(1),BracketedPaste=mode(2004);
      const cur=base+48;
      set(cur,20);set(colors,784);
      check(g.ghostty_render_state_get(render,18,cur));
      check(g.ghostty_render_state_get(render,19,colors));
      check(g.ghostty_render_state_get(render,4,base+8));
      const Lines=[],Runs=[];
      for(let y=0;y<rows;y++) {
        if(!g.ghostty_render_state_row_iterator_next(iter)) throw new Error();
        const [line,runs]=row();
        Lines.push(line);Runs.push(runs);
      }
      check(g.ghostty_render_state_clean(render));
      return {Renderer:"libghostty-vt",Lines,Runs,ApplicationCursor,BracketedPaste,
        CursorVisible:!!(u8(cur+4)&&u8(cur+11)),CursorX:Math.max(0,u16(cur+6)-!!u8(cur+10)),CursorY:u16(cur+8)};
    }
    return {resize,feed,screen};
  }
  return {open};
})();
