import type { components } from "../../shared/contract";
type Profile = components["schemas"]["RaceProfile"];

// A mirrored, two-tone insignia derived solely from the public-facing player
// number. It stays recognizable when a race's name or statistics change.
function RaceEmblem({ profile }: { profile: Profile }) {
  let seed = profile.player;
  const cells = [];
  for (let row = 0; row < 5; row++) {
    for (let col = 0; col < 3; col++) {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      if (seed & 0x80000000) {
        for (const x of col === 2 ? [2] : [col, 4 - col]) {
          cells.push(<rect key={row * 5 + x} x={22 + x * 11} y={21 + row * 11} width="10" height="10" rx="2" />);
        }
      }
    }
  }
  return <svg viewBox="0 0 98 104" className="race-emblem" role="img" aria-label={profile.name + " race emblem"}>
    <path d="M49 3 94 23V61Q94 82 49 101Q4 82 4 61V23Z" fill="#15201f" stroke="currentColor" strokeWidth="2"/>
    <path d="M49 10 88 27V60Q88 77 49 94Q10 77 10 60V27Z" fill="none" stroke="currentColor" opacity=".4"/>
    <g fill={`hsl(${profile.player * 137.5 % 360} 65% 75%)`}>{cells}</g>
  </svg>;
}

export function RaceProfile({ profile }: { profile: Profile }) {
  return <section className="panel profile-panel" aria-labelledby="profile-name">
    <div className="profile-identity"><RaceEmblem profile={profile} /><div><small>Race {profile.player}</small>
      <h2 id="profile-name">{profile.name}</h2></div></div>
    <div className="profile-stats">
      <section><h3>Standing</h3><dl>
        <div><dt>Technology level</dt><dd>{profile.tech}</dd></div>
        <div><dt>Morale</dt><dd>{profile.morale}</dd></div>
        <div><dt>Controlled planets</dt><dd>{profile.controlled_planets}</dd></div>
      </dl></section>
      <section><h3>Species attributes</h3><dl>
        <div><dt>Fighting ability</dt><dd>{profile.fighters}</dd></div>
        <div><dt>Metabolism</dt><dd>{profile.metabolism}</dd></div>
        <div><dt>Individual mass</dt><dd>{profile.mass}</dd></div>
      </dl></section>
    </div>
  </section>;
}
