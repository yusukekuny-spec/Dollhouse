# The game interview

The Manager asks 14 essentials first and keeps 90 questions for later. The split follows what game development guides ask for before anything is built.

## Sources

| Source | What it settles first |
| --- | --- |
| [Unity: a one-page design document](https://unity.com/blog/one-page-game-design-document) | Title, one-sentence concept, core loop, goal with win and lose, controls, must-haves, won't-haves, look and sound, inspiration, audience, milestones. Expand only once the game takes shape |
| [Game Developer: The Anatomy of a Design Document, part 1](https://www.gamedeveloper.com/design/the-anatomy-of-a-design-document-part-1-documentation-guidelines-for-the-game-concept-and-proposal) | A concept of one or two pages: introduction, description, key features, genre, platforms, and optionally concept art |
| [Game Design Skills: structure of a design document](https://gamedesignskills.com/game-design/gdd-structure-formatting-guidelines/) | Summary, goals, gameplay, design pillars and narrative overview. World, audio, art, characters, levels and interface are added as needed |
| [Game Dev Foundry: stages of game development](https://www.gamedevfoundry.com/StagesOfGameDevelopment.html) | Concept: pitch, platforms, audience, rough scope. Prototype: core loop, abilities, levels, progression, performance. Later: content details, balance, polish |
| [Game Developer: how to write a game design document](https://gamedeveloper.com/design/how-to-write-a-game-design-document) | A clear vision and the experience you aim for come before the rest |
| [MIT OpenCourseWare CMS.611J, Creating Video Games](https://ocw.mit.edu/courses/cms-611j-creating-video-games-fall-2014/pages/lecture-slides-and-readings/) | The course goes from a high level design to prototyping and testing |

## Essentials

| Step | Questions |
| --- | --- |
| The idea | One sentence, kind of game, goal with winning and losing |
| How it plays | What the player repeats, camera, controls |
| Look and feel | Feeling (the design pillars), look and sound, inspiration |
| Players and limits | Audience, platform, people and time |
| The first version | What it must have, what is left out on purpose |
| Pictures and sources | Concept art, screenshots, documents and links |

The camera question is our addition. The guides treat it as part of gameplay, but it changes what every art and scene module has to make.

Every answer, here and in the later questions, explains itself when the user points at it or reaches it with the keyboard. Where a picture says it better, there is a small drawing too. The texts are in `answers.js` and the drawings, which are our own, in `sketches.js`. A new answer needs a text, and the workspace check says so if it is missing.

## Later

- **While you prototype:** vision, players, core loop, controls, world, story, combat, levels, progression, multiplayer, technology, production.
- **While you build the full game:** characters, art, animation, sound, interface, accessibility, economy, acceptance.

Which topic belongs to which group is our reading of the sources above. Multiplayer is early because it is hard to add to a finished game.
