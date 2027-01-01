// Small drawings for the answers of the game interview, shown when the user
// points at one. They are our own, made of a few shapes, and take the
// colours of the window: a is the accent, s is soft, l is a line, i is ink.
const Sketches = (() => {
  const box = (x, y, w, h, c, r = 0) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" class="${c}"/>`;
  const dot = (x, y, r, c) => `<circle cx="${x}" cy="${y}" r="${r}" class="${c}"/>`;
  const shape = (points, c) => `<polygon points="${points}" class="${c}"/>`;
  const line = (d, c, w = 3, dash = "") => `<path d="${d}" class="line ${c}" stroke-width="${w}" ${dash ? `stroke-dasharray="${dash}"` : ""}/>`;
  const own = (tag, color) => tag.replace(/class="[^"]*"/, `fill="${color}"`); // a colour of its own, for the art styles
  // A figure that stands with its feet at y.
  const man = (x, y, c, k = 1) => dot(x, y - 32 * k, 7 * k, c) + box(x - 7 * k, y - 23 * k, 14 * k, 23 * k, c, 5 * k);
  const ground = (y = 82) => box(0, y, 200, 100 - y, "l");
  const grid = (x, y, k, rows, c) => rows.map((row, n) => [...row].map((v, m) => (v === "." ? "" : box(x + m * k, y + n * k, k - 1, k - 1, c[v] || c, 1))).join("")).join("");
  const tile = (x, y, c) => shape(`${x},${y} ${x + 28},${y + 14} ${x},${y + 28} ${x - 28},${y + 14}`, c);
  const hills = (sky, far, near, sun) => own(box(0, 0, 200, 100, ""), sky) + own(dot(150, 28, 13, ""), sun) + own(shape("0,70 50,34 96,70 140,44 200,74 200,100 0,100", ""), far) + own(shape("0,84 70,66 140,86 200,72 200,100 0,100", ""), near);

  const art = {
    // kinds of game
    "Action": () => ground() + man(62, 72, "a") + line("M74 54 L104 30", "i", 4) + line("M84 20 A44 44 0 0 1 116 62", "a", 3) + line("M20 44 H40 M14 56 H38 M22 68 H42", "s") + man(146, 82, "s", 1.5),
    "Adventure": () => shape("0,82 46,40 92,82", "l") + shape("60,82 128,26 200,82", "l") + ground() + man(30, 82, "a") + line("M46 90 C80 70 110 96 142 74", "a", 3, "2 7") + line("M150 62 l14 14 M164 62 l-14 14", "i", 4) + line("M88 82 V52", "s", 4) + shape("78,46 104,46 112,53 104,60 78,60", "s"),
    "Platformer": () => box(0, 84, 64, 16, "l", 3) + box(84, 62, 46, 10, "l", 3) + box(148, 38, 52, 10, "l", 3) + man(34, 84, "s") + line("M44 44 Q72 8 100 24", "a", 3, "2 7") + man(108, 62, "a") + dot(174, 24, 7, "a"),
    "Puzzle": () => grid(58, 66, 14, ["ss..ss", "ss.sss"], { s: "s" }) + grid(86, 14, 14, ["aa", "a."], { a: "a" }) + line("M100 46 V58 M94 53 L100 59 L106 53", "i", 3),
    "Role-playing": () => ground() + man(40, 82, "s", 0.8) + man(88, 82, "s", 1.15) + man(146, 82, "a", 1.6) + line("M170 76 V30 M162 62 H178", "i", 4) + line("M52 34 L100 18 M90 15 L101 18 L95 27", "a", 3),
    "Strategy": () => [0, 1, 2, 3, 4, 5].map((n) => [0, 1, 2].map((m) => box(22 + n * 27, 10 + m * 27, 25, 25, "l", 2)).join("")).join("") + dot(34, 22, 7, "a") + dot(34, 49, 7, "a") + dot(61, 49, 7, "a") + dot(142, 49, 7, "s") + dot(169, 76, 7, "s") + line("M164 32 V13", "i", 3) + shape("165,12 180,18 165,24", "s") + line("M72 49 H124 M116 43 L124 49 L116 55", "a", 3),
    "Simulation": () => dot(172, 20, 9, "a") + ground(64) + box(24, 38, 40, 28, "s") + shape("18,40 44,18 70,40", "i") + box(39, 50, 10, 16, "l") + [90, 112, 134, 156, 178].map((x) => line(`M${x} 70 V60 M${x} 92 V82`, "a", 3) + dot(x, 58, 5, "a") + dot(x, 80, 5, "a")).join(""),
    "Shooter": () => ground() + man(100, 82, "s", 1.5) + `<circle cx="100" cy="42" r="26" class="line a" stroke-width="3"/>` + line("M100 6 V28 M100 56 V78 M64 42 H86 M114 42 H136", "a", 3),
    "Horror": () => own(box(0, 0, 200, 100, ""), "#0d0b10") + own(shape("46,58 128,26 128,94", ""), "#6b5a2c") + own(dot(40, 46, 6, ""), "#d9ab62") + own(box(34, 54, 12, 24, "", 4), "#d9ab62") + own(dot(160, 40, 4, ""), "#f08a7e") + own(dot(176, 40, 4, ""), "#f08a7e"),
    "Survival": () => ground() + shape("18,82 52,36 86,82", "s") + shape("42,82 52,58 62,82", "l") + line("M102 84 L126 76 M102 76 L126 84", "i", 4) + shape("104,76 114,48 124,76", "a") + line("M164 82 V58", "s", 6) + shape("144,62 164,20 184,62", "s"),
    "Racing": () => box(0, 40, 200, 56, "l") + line("M0 68 H200", "s", 2, "12 10") + [[96, 46, "a"], [40, 74, "s"]].map(([x, y, c]) => box(x, y, 44, 14, c, 5) + box(x + 11, y - 7, 20, 10, c, 4) + dot(x + 10, y + 14, 5, "i") + dot(x + 34, y + 14, 5, "i")).join("") + line("M166 40 V6", "i", 3) + grid(168, 6, 7, ["i.i", ".i.", "i.i"], { i: "i" }),
    "Fighting": () => box(14, 10, 76, 9, "l", 3) + box(14, 10, 58, 9, "a", 3) + box(110, 10, 76, 9, "l", 3) + box(146, 10, 40, 9, "s", 3) + ground() + man(70, 82, "a", 1.25) + man(132, 82, "s", 1.25) + line("M78 60 L108 56", "a", 6) + line("M112 42 l6 -6 M117 54 h9 M112 66 l6 6", "i", 3),
    "Cards or board": () => `<g transform="rotate(-14 60 60)">${box(40, 22, 40, 58, "l", 5)}</g>` + box(66, 18, 40, 60, "s", 5) + `<g transform="rotate(14 112 60)">${box(92, 20, 40, 58, "a", 5)}${dot(112, 49, 8, "i")}</g>` + box(150, 50, 32, 32, "i", 6) + [[158, 58], [174, 58], [166, 66], [158, 74], [174, 74]].map(([x, y]) => dot(x, y, 2.6, "a")).join(""),
    "Visual novel": () => dot(56, 30, 15, "a") + box(32, 47, 48, 40, "a", 16) + box(110, 12, 70, 13, "l", 4) + box(110, 30, 70, 13, "l", 4) + box(10, 64, 180, 30, "i", 5) + line("M20 74 H150 M20 84 H110", "l", 3),
    // cameras
    "2D from the side": () => box(0, 82, 200, 18, "l") + box(110, 54, 52, 9, "l", 2) + man(50, 82, "a") + shape("176,82 186,62 196,82", "s") + dot(136, 42, 6, "s") + line("M68 62 H92 M85 56 L92 62 L85 68", "i"),
    "2D from above": () => line("M20 8 H180 V92 H116 M84 92 H20 V8 M96 8 V46 M96 46 H60", "s", 6) + dot(128, 54, 9, "a") + box(36, 20, 30, 18, "l", 3) + dot(51, 29, 5, "s") + box(150, 20, 18, 30, "l", 3),
    "Tilted from above": () => [[100, 8], [72, 22], [128, 22], [44, 36], [100, 36], [156, 36], [72, 50], [128, 50], [100, 64]].map(([x, y]) => tile(x, y, "l")).join("") + shape("128,8 156,22 128,36 100,22", "s") + shape("100,22 128,36 128,56 100,42", "i") + shape("156,22 128,36 128,56 156,42", "l") + man(74, 62, "a", 0.8),
    "3D, behind the character": () => shape("84,30 116,30 200,100 0,100", "l") + line("M100 32 V42 M100 50 V62", "s") + box(18, 24, 26, 40, "s", 2) + box(158, 24, 26, 40, "s", 2) + man(100, 104, "a", 1.5),
    "3D, through their eyes": () => box(74, 30, 52, 40, "s") + shape("0,0 74,30 74,70 0,100", "l") + shape("200,0 126,30 126,70 200,100", "l") + line("M100 43 V57 M93 50 H107", "i", 2) + shape("38,100 62,74 74,80 66,100", "a") + shape("162,100 138,74 126,80 134,100", "a"),
    "Fixed camera": () => shape("38,30 176,54 176,96 96,96", "l") + box(14, 14, 28, 18, "i", 3) + shape("42,18 52,13 52,33 42,28", "i") + man(134, 88, "a") + line("M28 32 V46", "s", 4),
    "Mostly text and pictures": () => box(20, 12, 62, 50, "l", 3) + shape("24,58 44,32 58,48 66,40 78,58", "s") + dot(66, 25, 5, "a") + line("M96 18 H180 M96 32 H172 M96 46 H180 M96 60 H148", "s") + box(20, 74, 74, 15, "a", 5) + box(104, 74, 74, 15, "l", 5),
    // art styles
    "Pixel art": () => grid(68, 6, 8, ["..aaaa..", ".aaaaaa.", ".flfflf.", ".ffffff.", "..ssss..", ".ssssss.", "f.ssss.f", "..llll..", "..l..l..", ".ss..ss."], { a: "a", s: "s", l: "l", f: "i" }),
    "Hand-drawn": () => line("M10 84 C50 79 90 88 190 82", "s") + line("M50 82 C48 64 51 56 49 46 C66 45 88 48 105 45 C104 60 107 70 105 83", "i") + line("M40 50 C56 36 66 24 78 15 C90 27 102 36 116 49", "i") + line("M70 82 C71 74 69 68 71 62 C76 61 80 62 85 61 C86 68 84 76 85 82", "a") + line("M150 82 C148 70 152 62 150 52 M150 54 C132 50 138 26 150 28 C166 24 170 50 150 54", "a"),
    "Cartoon 3D": () => ground() + `<ellipse cx="100" cy="84" rx="40" ry="6" class="s"/>` + dot(100, 48, 34, "a") + `<ellipse cx="88" cy="28" rx="12" ry="6" fill="#fff" opacity=".45"/>` + own(dot(88, 46, 9, ""), "#fff") + own(dot(114, 46, 9, ""), "#fff") + own(dot(90, 47, 4, ""), "#211d26") + own(dot(116, 47, 4, ""), "#211d26") + `<path d="M88 64 Q101 74 114 64" fill="none" stroke="#211d26" stroke-width="3" stroke-linecap="round"/>`,
    "Simple 3D shapes": () => own(shape("20,88 78,18 84,88", ""), "#8f8799") + own(shape("78,18 84,88 130,88", ""), "#5f5869") + own(shape("78,18 64,35 80,42 90,37", ""), "#efeaf3") + own(shape("150,40 130,76 152,82", ""), "#6fa37f") + own(shape("150,40 152,82 174,74", ""), "#457556") + own(shape("148,80 156,80 156,90 148,90", ""), "#7a5a3a") + line("M10 90 H190", "s", 2),
    "Realistic": () => `<defs><radialGradient id="sk-r" cx=".35" cy=".3" r=".8"><stop offset="0" stop-color="#fff3dc"/><stop offset=".3" stop-color="#d9a45c"/><stop offset=".75" stop-color="#6a3f1a"/><stop offset="1" stop-color="#3b2210"/></radialGradient><linearGradient id="sk-s" x2="0" y2="1"><stop offset="0" stop-color="#3a4150"/><stop offset=".62" stop-color="#8b93a3"/><stop offset=".63" stop-color="#57504a"/><stop offset="1" stop-color="#2c2724"/></linearGradient><filter id="sk-b"><feGaussianBlur stdDeviation="4"/></filter></defs><rect width="200" height="100" fill="url(#sk-s)"/><ellipse cx="118" cy="82" rx="46" ry="7" fill="#000" opacity=".55" filter="url(#sk-b)"/><circle cx="98" cy="50" r="33" fill="url(#sk-r)"/>`,
    "Paper or clay": () => own(box(0, 0, 200, 100, ""), "#bcd3d6") + [["0,50 40,38 90,52 150,34 200,48 200,100 0,100", "#8fb3a0"], ["0,68 60,54 120,72 200,58 200,100 0,100", "#5f8f78"], ["0,84 80,74 150,88 200,80 200,100 0,100", "#3c6a56"]].map(([p, c]) => `<polygon points="${p}" fill="#000" opacity=".22" transform="translate(2 -3)"/>` + own(shape(p, ""), c)).join("") + own(dot(44, 22, 11, ""), "#f2e2b5"),
    "Dark": () => hills("#14121c", "#262233", "#0c0a11", "#8d86a3"),
    "Bright and colourful": () => hills("#8fd3f4", "#f48fb1", "#66bb6a", "#ffd54f"),
    "Quiet, few sounds": () => line("M10 50 H70 C76 50 76 42 82 42 S88 58 94 58 S100 50 106 50 H190", "s"),
    "Strong music": () => [22, 44, 70, 52, 84, 60, 36, 74, 48, 28].map((h, n) => box(14 + n * 17, 50 - h / 2, 10, h, n % 3 ? "s" : "a", 4)).join(""),
  };
  return { has: (name) => Object.hasOwn(art, name), names: Object.keys(art),
    svg: (name) => (Object.hasOwn(art, name) ? `<svg viewBox="0 0 200 100" aria-hidden="true">${art[name]()}</svg>` : "") };
})();
