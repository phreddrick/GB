import type { ReactNode } from "react";
import "./style.css";

export function Layout({ title, children, onHome, hideSpeciesEditor = false }: { title: string; children: ReactNode; onHome?: () => void; hideSpeciesEditor?: boolean }) {
  return <>
    <header><div className="bar"><strong>Galactic Bloodshed</strong>
      <nav aria-label="Clients">{[["/racegen/", "Species editor"], ["/game/", "Game status"], ["/game/home/", "Home system"]].filter(([url]) => url !== "/racegen/" || !hideSpeciesEditor).map(([url, label]) =>
        <a key={url} href={url} onClick={url === "/game/home/" && onHome ? event => {
          if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
          event.preventDefault(); onHome();
        } : undefined} aria-current={title === label ? "page" : undefined}>{label}</a>
      )}</nav>
    </div></header>
    <main><h1>{title}</h1>{children}</main>
  </>;
}
