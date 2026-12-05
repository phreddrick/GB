import type { ReactNode } from "react";
import "./style.css";

export function Layout({ title, children }: { title: string; children: ReactNode }) {
  return <>
    <header><div className="bar"><strong>Galactic Bloodshed</strong>
      <nav aria-label="Clients">{[["/racegen/", "Species editor"], ["/game/", "Game status"], ["/game/home/", "Home system"]].map(([url, label]) =>
        <a key={url} href={url} aria-current={title === label ? "page" : undefined}>{label}</a>
      )}</nav>
    </div></header>
    <main><h1>{title}</h1>{children}</main>
  </>;
}
