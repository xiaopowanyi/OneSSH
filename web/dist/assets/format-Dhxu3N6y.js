function e(t){return t<1024?`${t} B`:t<1048576?`${(t/1024).toFixed(1)} KiB`:`${(t/1048576).toFixed(1)} MiB`}function r(t){return new Date(t*1e3).toLocaleString()}export{r as a,e as f};
