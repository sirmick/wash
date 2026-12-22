import {createSignal} from "solid-js";
function helper(){return 1;}
export function View(){ const [n] = createSignal(helper()); return <div>{n()}</div>; }
