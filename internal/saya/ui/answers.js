// What each answer of the game interview means, in plain words, for whoever
// points at it. A question starts with its number or the name of its field.
// A line with ? explains the question itself. Every other line is an answer,
// spelled as in piya.js, and its meaning after the first colon and space.
const Answers = (() => {
  const all = {}, questions = {};
  let key = "";
  for (const line of `
# genre
Action: Tests your reflexes. You win by reacting fast and aiming or timing well, like Devil May Cry.
Adventure: Tests your curiosity. You explore, talk and find things out, with little need to be fast, like Monkey Island. If it also needs quick hands, pick Action too.
Platformer: You run and jump from place to place without falling, like Super Mario.
Puzzle: You stop and think to find the solution, like Tetris or Portal.
Role-playing: You play a character who grows stronger and whose choices matter, like Final Fantasy.
Strategy: You plan ahead and command many units or a whole country, like Civilization.
Simulation: You run something that works like the real thing, such as a farm, a city or a plane, like The Sims.
Shooter: Most of the time you aim and shoot, like Doom.
Horror: It is meant to scare you. You often feel weak or hunted, like Resident Evil.
Survival: You gather food, tools and shelter to stay alive, like Minecraft in survival mode.
Racing: You try to be the fastest to the finish, like Mario Kart.
Fighting: Two fighters face each other in short rounds, like Street Fighter.
Cards or board: You take turns with cards, dice or pieces, like Hearthstone or chess.
Visual novel: You mostly read a story with pictures and sometimes choose what happens, like Ace Attorney.
# goal
Finish the story: There is a last scene, and then it is over.
Beat every level: One after the other, until the last one is done.
Survive as long as possible: It always ends badly. The question is when.
Get the best score or time: The player competes with a number.
Build or collect everything: It is done when nothing is missing.
Beat other players: Somebody wins and somebody loses.
No ending, play freely: The players set their own goals.
The player cannot lose: No "game over". Good for calm games and for children.
# loop
Explore: Go and see what is there.
Fight: Attack, defend and win against others.
Jump and climb: Getting somewhere is the challenge.
Solve puzzles: Think until it works.
Talk: Ask, listen and answer.
Sneak: Get past others without being seen or heard.
Collect: Pick things up and have more and more.
Build: Put things into the world, such as houses, walls or machines.
Craft: Combine materials into something new, such as wood and stone into an axe.
Manage: Divide money, time or people, and deal with what follows.
Drive or fly: Steer something that is faster than walking.
Choose: Decide something that changes what happens next.
# view
2D from the side: A flat world seen from the side. You move left, right, up and down, like Super Mario Bros.
2D from above: You look straight down, as on a map, like the first Zelda.
Tilted from above: You look down at an angle, so you see the top and the sides of things. Also called isometric, like Diablo.
3D, behind the character: The camera follows behind, so you see your character. Also called third person, like Tomb Raider.
3D, through their eyes: You see what the character sees, often only their hands. Also called first person, like Minecraft.
Fixed camera: The camera stays in one spot in each room while the character moves, like the first Resident Evil.
Mostly text and pictures: You read and pick what to do. There is little or nothing to steer.
# controls
Gamepad: Two sticks and buttons. Comfortable on a sofa.
Keyboard and mouse: Exact aiming and many keys.
Touch screen: Fingers on the glass. They also cover part of the picture.
Only one or two buttons: Everybody can play at once.
# feel
Tense: Something could happen at any moment.
Powerful: Nothing can stop them.
Curious: What is behind that door?
Relaxed: No hurry and no pressure, like a walk.
Scared: They would rather not go on, but they do.
Clever: They found it out by themselves.
Amused: They smile or laugh out loud.
Moved: It touches them, happy or sad.
Free: They go where they like and do what they like.
Part of a team: They need the others, and the others need them.
# style
Pixel art: Pictures made of visible little squares, as on old consoles.
Hand-drawn: Looks drawn or painted by hand, with lines that are not perfect.
Cartoon 3D: Round, simple 3D figures with big shapes and clear colours.
Simple 3D shapes: 3D made of few flat surfaces, with visible edges. Also called low poly. Quick to make.
Realistic: Light, shadow and surfaces close to a photo. The most work of all.
Paper or clay: Looks built by hand from paper, clay or cloth.
Dark: Little light and muted colours.
Bright and colourful: Lots of light and strong, cheerful colours.
Quiet, few sounds: Mostly silence, wind or footsteps, so every sound counts.
Strong music: The music leads the mood and is heard most of the time.
# audience
People new to games: They know none of the usual buttons and rules.
Casual players: They play now and then, in short sessions, and do not want to learn much first.
Experienced players: They play a lot, know the usual controls and like a challenge.
Children: Little reading, clear goals and nothing too scary.
Families: Big and small play together or take turns.
Friends playing together: They sit next to each other or meet online.
People who love stories: They play to find out what happens.
Just me: You make the game that you want to play yourself.
# platform
Linux: Fewer players, but the Steam Deck runs it too.
Windows: Most people who play on a computer use it.
Mac: Fewer players, and Apple wants programs to be signed.
Steam Deck: A small computer with a gamepad built in. It runs Linux.
Web browser: Opens with a link, nothing to install. It must be small.
Android: Phones and tablets of many sizes and speeds.
iPhone or iPad: Needs a Mac to build and a paid Apple account.
Console: PlayStation, Xbox or Switch. You need a contract with the maker.
# effort
Just me: Keep it small. You do everything yourself.
Two to five people: Agree on who does what.
A bigger team: Somebody has to plan full time.
A weekend: One idea, one level, no extras.
A month: A small game that is really finished.
A few months: Several levels and proper art.
A year or more: A big project. Show it to others early.
No deadline: No stress, but set yourself small goals, or it never ends.
# scope
The main action feels good: What the player does most, such as jumping or talking, is already fun on its own.
One level or area: One place that shows what the game is like.
One kind of enemy: One that works well is enough to test fighting.
One puzzle: It shows whether thinking about it is fun.
One character to talk to: It shows how conversations work.
A start and an end: You can begin, finish and start again, even if it takes two minutes.
A simple menu: Start, settings and quit.
Saving: The game remembers where you stopped. A very short first version rarely needs it.
Placeholder art is fine: Simple boxes or borrowed pictures stand in until the real ones are made.
Basic sounds: Steps, hits and clicks. Even simple ones make a big difference.
# avoid
Online play: Playing over the internet. One of the hardest things to build.
Open world: One big world where the player can go anywhere at any time. A lot of work to fill.
Voice acting: Recording people who speak the lines.
Crafting: Combining materials into new things.
Many endings: Every ending has to be written, drawn and tested.
Character creator: A screen where players design their own character.
Cutscenes: Short film scenes during which the player only watches.
Many languages: All text has to be translated and has to fit.
Violence: Nobody gets hurt in this game.
In-game purchases: Selling extras for real money inside the game.
# 0.0
Curious: They see something they want to understand.
Safe: Nothing can go wrong yet, so they dare to try things.
In danger: Something is after them from the very start.
Strong: They can do impressive things right away.
Lost: They do not know where they are. That can be a mood, but the controls must still be clear.
# 0.2
Different choices: A second game goes another way because the player decides differently.
Random levels: The game puts the levels together anew each time.
Harder modes: The same game again, with stronger enemies or stricter rules.
Secrets: There are things that nobody finds the first time.
Better scores: The player wants to beat their own result or a friend's.
It is not: One good time through is enough, like a film.
# 0.4
Too slow: Long walks, long waits or long talks between the good parts.
Too hard: Players give up before they see what makes it good.
Too much reading: The story is told in long texts instead of in play.
Too violent: Blood or cruelty that does not suit the mood.
Too cute: So sweet that nothing feels serious.
Too much grinding: Repeating the same easy thing many times just to get stronger.
# 1.1
5 minutes: On the bus or in a break. It has to start quickly and stop at any time.
15 minutes: One or two short rounds or levels.
Half an hour: Time for one proper chapter or mission.
An hour: Time to explore and get into a story.
A whole evening: Long plans and big worlds, with a clear place to pick up again.
# 1.2
None: The game teaches everything, even how to move.
They have played games before: They know how to move and look around with a gamepad or a mouse.
They know this kind of game: You can skip the basics and start with what is special.
# 1.3
Timing: Pressing at exactly the right moment.
Planning ahead: Thinking several steps before acting.
Knowing the map: Remembering where things are and which way is fastest.
Using every tool: Finding clever uses for everything the game gives them.
Taking risks: Giving up safety for a bigger reward.
# 1.4
People new to games: They do not know that a stick moves the camera or that red barrels explode.
People new to 3D cameras: Moving and looking around at the same time takes practice.
Young children: Little reading, big buttons and no hard punishments help them.
People who skip tutorials: They learn only what the first minutes of play teach them.
# 2.1
The player gets stronger: After each round they have more health, moves or better tools.
The world changes: Something in the world is different because of what they did.
The story moves on: Each round shows a bit more of the story.
It gets harder: The same task comes back, a little tougher.
New places open: They can go where they could not go before.
# 2.2
Nothing, try again: The player is back in a second. Good for very hard games.
A little time: They repeat the last half minute or so.
Back to the last checkpoint: They return to the last saved spot and play that part again.
Items or money: They go on, but have lost something they collected.
The whole run: They start from the beginning. Common in games with short rounds.
# 2.3
What to spend: There is never enough for everything.
Whom to trust: People may lie, and the player finds out later.
Fight or flee: Winning brings something, but losing costs more.
Which way to go: Each way has something the others do not.
What to give up: They can only keep one of two good things.
# 2.4
After each level: The end of a level is a natural stop.
At save points: Certain places where the game remembers everything.
At the end of a day: A day in the game ends, and so can the evening.
At any moment: The game saves all the time, so nothing is ever lost.
# 3.0
At home: A calm, familiar place, so that the change that follows is felt.
In the middle of danger: No introduction. The player has to act at once.
In a strange place: The player learns about the world together with the character.
On a journey: Already on the way somewhere, with a reason to go on.
In a town: People to talk to and several things to do from the start.
# 3.1
On foot: Places should be close together, or the way itself should be interesting.
By vehicle: Big distances, and the vehicle can become part of the game.
On an animal: Faster than walking, and a companion too.
By fast travel: Pick a known place on the map and be there at once.
Through doors or portals: Step through and be somewhere else, with no way in between.
Level by level: The game takes the player to the next place by itself.
# 3.2
Like our world: Things fall, people get tired, and nobody has to explain it.
Magic: Impossible things happen. Decide early what magic cannot do.
Advanced technology: Robots, spaceships or machines that do not exist yet.
Strange physics: For example, gravity turns around or time runs backwards.
After a disaster: The old world is broken, and people live in what is left.
# 3.3
A tall building: Seen from everywhere, so players always know where they are.
Mountains or trees: Natural shapes that stand out from the rest.
Lights: The eye goes to what is bright, above all at night.
Sounds: A waterfall or a bell that leads the way.
Signs and paths: Plain directions, like on a real road.
# 3.4
They stay the same: Least work, and players can learn the places by heart.
Day and night: Light, people and dangers change with the hour.
Weather or seasons: Rain, snow or autumn change how a place looks or plays.
After the player's actions: What they build, break or win stays that way.
As the story moves on: The same place looks different in each chapter.
# 4.0
Escape: Get out of somewhere or away from someone.
Find someone: A missing person gives a reason to ask and search.
Find something: An object that everybody wants or needs.
Stop a threat: Something bad happens unless the player acts.
Earn a living: Work, pay the bills and slowly do better.
Understand what happened: The player puts the truth together piece by piece.
# 4.1
Against a person: One opponent with their own reasons.
Against nature: Cold, hunger, the sea or a storm.
Against oneself: Fear, guilt or a bad habit the character has to beat.
Against a group or system: A company, a state or rules that treat people badly.
Against time: Something ends soon, whatever the player does.
There is none: A calm game can do without a conflict.
# 4.2
? "Agency" means how much the player's choices count.
One fixed ending: Everybody sees the same ending. Least work, and it can be told best.
Small differences: The same ending, with other details, such as who is still there.
A few different endings: Two to five endings, depending on a few big choices.
Everything depends on choices: Many ways through the story. Most of the work is never seen by one player.
# 4.3
A journal: A book in the game that notes what happened and what is next.
A short recap: "Previously…", shown when they come back.
Characters remind them: Someone mentions the plan again when asked.
A clear next goal: One line that says what to do now.
The plot is simple enough: Nobody can lose the thread.
# 4.4
Gore: Blood and wounds shown in detail.
Swearing: Rude words. They also raise the age rating.
Romance: Love stories between characters.
Real politics: Parties, leaders and conflicts of today.
Real religion: Beliefs that people hold in real life.
Jokes that break the mood: Gags in the middle of a serious moment.
# 5.0
One fixed character: The same person for everybody, with their own voice and past.
One of several characters: Pick one at the start. Each plays differently.
A group: The player leads several at once or switches between them.
A character they make: The player decides on the looks, the name or the skills.
No character: The player is a hand, a mayor or just the one who clicks.
# 5.1
Looks: Hair, clothes and colours, with no effect on play.
Skills: What the character is good at, and so how problems are solved.
What they say: Answers in conversations show who they are.
Whom they help: Taking a side tells more than words.
None, the character is fixed: The story decides who they are.
# 5.2
? Companions are characters who come along.
They fight: They attack enemies by themselves or on command.
They solve puzzles: They hold a door, reach high places or know something.
They carry things: They take what the player has no room for.
They only talk: They bring company, jokes and hints.
There are none: The player is alone, which can be a mood too.
# 5.3
Short and dry: Few words. What is not said matters.
Funny: People remember the lines that made them laugh.
Poetic: It sounds like a tale or a song.
Every character has their own way of speaking: You know who talks without seeing the name.
There is no dialogue: Looks, music and actions tell everything.
# 5.4
Through the story: They change in scenes that everybody sees.
Through the player's choices: They become kinder, harder or braver depending on what the player does.
New skills: They grow by learning what they could not do before.
New looks: Clothes, scars or age show what happened to them.
They stay as they are: They are the calm point while the world changes.
# 6.0
Fast and constant: Hardly a pause. Players act before they think.
Short bursts with pauses: A quick fight, then time to breathe and get ready.
Slow and careful: Every strike counts and every mistake hurts.
Turn by turn: First one side acts, then the other. There is time to think.
# 6.1
Dodge: Step or roll out of the way at the right moment.
Block: Hold up a shield or an arm and take less damage.
Parry: Hit the attack away just as it lands. Hard, and then the enemy is open.
Take cover: Hide behind a wall or a crate.
Keep a distance: Stay out of reach and attack from far away.
Heal: Take the hit and repair the damage afterwards.
# 6.2
A sound: A hiss or a shout just before the attack. It also works for what is behind you.
A flash or colour: The enemy lights up just before it strikes.
The enemy's pose: It raises its arm, so you know what comes.
Marks on the ground: A shape shows where the hit will land.
Music: It changes as soon as an enemy is near.
# 6.3
? Bosses are especially strong enemies, often at the end of a level.
Several phases: When they are half beaten, they start to fight in another way.
One new trick: They test one thing the player has just learned.
Size: They fill the screen, and you can climb them or hide under them.
Their arena: The place of the fight is half of the challenge.
There are no bosses: The game gets its high points in another way.
# 6.4
? "Balanced" means neither too easy nor unfair.
By the number of enemies: Two are easy, six are a challenge.
By the mix of enemies: One shoots while another runs at you.
By the place: Narrow halls, open fields or high ground change the same fight.
By the player's strength: Enemies grow along with the player.
By playtesting: Watch people play and change what is too hard.
# 7.0
A new move: Such as a double jump. Old places suddenly offer more.
A new tool: A lamp, a hook or a key that solves new problems.
A new place: The world grows a little.
A new character: Somebody else to play or to travel with.
A cosmetic: A new look that changes nothing in play.
# 7.1
New moves: The player does things they could not do before.
New weapons or tools: Each has its own use, not just a bigger number.
Passive bonuses: They work by themselves, such as walking faster or healing slowly.
Trade-offs: One thing gets better and another gets worse.
None: The player gets better, not the character.
# 7.2
? A "build" is the set of skills and equipment a player has put together.
At any time, for free: Players try things out without fear.
At certain places: For example at a campfire or in a shop.
At a cost: Possible, but it takes money or a rare item.
Never: Every choice counts. A wrong one can hurt for hours.
There are no builds: Everybody has the same skills.
# 7.3
Items: Something useful lies at the end of the detour.
Secrets and stories: A letter, a picture or a hidden room that tells something.
Shortcuts: The next trip gets shorter.
Views: A beautiful place is a reward too.
New moves: Those who search can do more.
# 7.4
? "Grinding" means repeating something easy many times to get stronger.
Rewards shrink: The tenth easy fight brings almost nothing.
Enough comes from normal play: Nobody ever has to stop and collect.
Nothing can be farmed: Every enemy and every chest exists only once.
Grinding is fine: Some players find it relaxing.
# 8.0
Money: There is always something they cannot afford yet.
Ammunition: Every shot is a decision.
Healing: Small mistakes add up.
Time: They cannot do everything in one day.
Space to carry: They have to leave things behind.
Nothing: They can try everything without worry.
# 8.1
Fixed: A potion always costs the same. Easy to understand.
They rise with progress: Later things cost more, so money keeps its worth.
Supply and demand: What everybody buys gets dearer, and what nobody wants gets cheaper.
Haggling: The player can argue about the price.
There are no shops: Everything is found, made or given.
# 8.2
? So that players do not end up with so much that nothing matters any more.
Upkeep: A house, a ship or a team costs money every day.
Limited space: Bags and chests are full at some point.
Expensive goals: There is always something big to save for.
Things wear out: Tools break and have to be replaced.
Nothing needs to: Getting rich is part of the fun.
# 8.3
Craft: They make things from what they find.
Trade with characters: They buy and sell in shops or with travellers.
Trade with players: Needs online play and protection from cheating.
Neither: They use what they find.
# 8.4
Sell them: Old things become money.
Take them apart: Old things become materials for new ones.
Store them: They wait in a chest at home.
They are lost: Whoever leaves something behind does not get it back.
# 9.0
? The place where players learn how the game works.
One safe room: Nothing can happen, so they try all the buttons.
The first level teaches by itself: Built so that players find out what to do without being told.
A separate training area: For those who want it. Others skip it.
Hints during play: A short line appears when it is needed for the first time.
No tutorial: Finding out how it works is part of the game.
# 9.1
? "Navigable" means that players find their way.
Clear paths: The way looks like a way, and the rest does not.
Landmarks: Something big is seen from everywhere.
A map: Players look it up when they are lost.
Light and colour: What matters is brighter than the rest.
One way forward: They cannot get lost, but there is less to discover.
# 9.2
Hidden paths: Those who look closely get there sooner.
Hard jumps: The short way needs skill. The long way is safe.
Doors that open from the other side: Once you are through, the way back is short.
Skipping fights: Good players sneak or run past.
None: Everybody takes the same way.
# 9.3
Side quests: Small stories next to the main one.
Collectibles: Things hidden all over, for those who want to find them all.
Time challenges: Can you do it faster?
Hidden rooms: Nobody tells you that they exist.
There are none: The game stays on its one path.
# 9.4
Step by step: Every level is a little harder than the one before.
In waves with calm parts: Hard, easy, harder, easy. Players can catch their breath.
The player chooses: Easy, normal or hard, picked in the menu.
It adapts to the player: The game watches how it goes and becomes easier or harder by itself.
# 10.1
? A silhouette is the outline, as if the figure were all black.
Friend or enemy: One look is enough to know whether to shoot.
What it can do: Wings fly, big arms hit, a long barrel shoots far.
How strong it is: The bigger and spikier, the more dangerous.
Its personality: Proud, shy or tired, just from the way it stands.
# 10.2
Red: Most people understand it at once.
Orange or yellow: Like fire and warning signs.
Purple: Often used for poison and magic.
Black: Holes, smoke and things without a face.
Shape instead of colour: Spikes are dangerous, round things are safe. It also helps people who see colours differently.
# 10.3
Flat colours: No shadows at all, like a poster. Quick to make.
Simple light and shadow: One light side and one dark side.
Stylised but rich: Soft light and shine, but still clearly drawn.
Close to real: Metal, skin and cloth look as they do in life. The most work.
# 10.4
Simple and consistent: Little detail, but everything fits together.
Like a polished small game: Every screen is finished with care, by a small team.
Like a big studio's game: Needs many people, or a very short game.
# 11.0
? "Snappy" means how directly the character follows the button.
Instant: Full speed at once and a dead stop. Best for exact jumps.
Quick with a little weight: A short start and a short slide. Feels natural.
Heavy and slow: It takes time to get going and to stop. Feels big and strong.
# 11.1
All of them: Players can always change their mind.
Everything except attacks: Once you strike, you have to finish it.
Only walking: Every other action is a decision you cannot take back.
None: What was started is finished. Slow and deliberate.
# 11.2
Slow starts and stops: Heavy things take time to move.
Landing effects: Bent knees and a cloud of dust after a jump.
Camera shake: The picture trembles when something heavy lands. Let players turn it off.
Footsteps: Loud and deep for the big ones, soft for the small ones.
They are light: They float, hop or fly.
# 11.3
? How smoothly one movement turns into the next.
Walk to run: Players see it all the time.
Run to jump: The jump must start at once and still look right.
Attack to attack: Several strikes in a row should flow.
Getting hit: It shows that it hurt, without taking the controls away for long.
Picking things up: Done so often that it must be quick.
# 11.4
Breathe: A slight movement, so nobody looks frozen.
Look around: They seem to notice the world.
Fidget: They scratch their head or play with a coin.
Talk: They hum or say something to the player.
Nothing: They stand still, which suits robots, statues and simple styles.
# 12.0
? "Audible cues" are sounds that tell the player something.
Hits: You hear that you hit, or that you were hit.
Danger: A warning before it happens.
Picking things up: A small, pleasant sound. Players will hear it a thousand times.
Menus: Soft clicks show that a button worked.
Success: A short tune when something is done.
Footsteps: They tell who is coming, and on what ground.
# 12.1
? "Ambience" is the sound of a place, such as wind, birds or machines.
Every area has its own: You know with your eyes closed where you are.
Only indoors and outdoors: Two sounds are enough for a small game.
With the time of day: Birds in the morning, crickets at night.
With danger: The birds fall silent when something is near.
It stays the same: One calm sound for the whole game.
# 12.2
Before danger: Sudden silence makes people careful.
In sad moments: Silence can say more than violins.
While exploring: You hear your steps and the world.
In menus: A rest for the ears.
Never: The music is always there and carries the game.
# 12.3
No voices: Text only. Cheapest, and easy to translate.
Sounds instead of words: They mumble or beep in their own way.
Some spoken lines: Greetings, shouts and the most important scenes.
Full voice acting: Every line is spoken. Expensive, and hard to change later.
One language: Add others later, if people ask.
Several languages: Plan room for longer words from the start.
# 12.4
One volume: One slider for everything. Enough for a very small game.
Music and effects apart: Many people turn the music down and keep the effects.
Voices apart: So speech can be made louder than the rest.
Subtitles: Text for everything that is said.
Mono sound: The same sound in both ears, for people who hear with only one.
# 13.2
? "Targeting" means how the player picks what to hit.
Aim by hand: The player moves the crosshair all by themselves.
Aim with help: The crosshair slows down or pulls a little near a target.
Lock on: One button fixes the view on one enemy until you let go.
Nearest target: The game hits whoever is closest.
There is no targeting: Hits go straight ahead, or there is nothing to hit.
# 13.3
? "Remapping" lets players choose which button does what.
All of them: Best for left-handed players and people who cannot reach every button.
Only the keyboard: Keyboards differ from country to country, so this matters most.
Only the gamepad: For games that are played with a gamepad anyway.
None: Fine if the game needs only one or two buttons.
# 13.4
Everything: The whole game works with one hand.
Menus: At least starting, saving and settings.
Moving around: Exploring works with one hand, fighting needs two.
None: Two hands are needed. Say so before people buy it.
# 14.0
Health: How much more the player can take.
Ammunition or energy: How often they can still act.
Map: Where they are and what is around them.
Goal: What they are supposed to do now.
Time or score: For games about being fast or good.
Nothing: An empty screen. The character and the world show how things stand.
# 14.1
? "Objectives" are the things to do next.
On the screen: A short line in a corner, always there.
In a journal: A list they open when they want it.
On the map: A mark shows where to go.
From characters: They ask someone and have to listen.
In the world itself: Smoke on the horizon or an open door shows the way.
# 14.2
? The "inventory" is everything the player carries.
A short list: Names below each other. Fine for up to about ten things.
A grid: Every thing takes up squares, like in a suitcase.
By category: Weapons, food and keys each have their own page.
A few quick slots: Four or so, each on its own button, without a menu.
There is none: The player carries nothing, or just one thing.
# 14.3
The game pauses: No stress. Not possible online.
Time slows down: A little pressure, but still time to choose.
The game goes on: Opening the bag in a fight is a risk.
# 14.4
Exact numbers: "Hurts a lot" instead of "37 damage".
Enemy health: You see it in how they move, not on a bar.
Secrets on the map: The map does not show that something is missing.
How choices work: Players do not learn at once what an answer will change.
Nothing: Everything is open, good for games about planning.
# 15.0
Small text: Hard to read on a TV or a small screen.
Colour-only hints: About one man in twelve does not see red and green apart well.
Sound-only hints: Lost for people who cannot hear, or who play without sound.
Fast button presses: Hammering a button hurts or is impossible for some.
Holding buttons: Let players press once to start and once to stop.
Flashing lights: They can cause seizures. Best avoided entirely.
# 15.1
On from the start: Nobody has to look for the setting before the first scene.
With the speaker's name: So you know who is talking.
Adjustable size: Small, medium and large.
With a dark background: Readable on snow as well as at night.
With sounds described: Such as [door creaks], not only what is said.
# 15.2
Shapes: Every colour has its own form as well.
Patterns: Stripes and dots tell the areas apart.
Text: The word stands next to it.
Sounds: Each one sounds different too.
Other colour sets: Players pick colours they can tell apart, such as blue and orange.
# 15.3
? Movement on the screen makes some people feel sick.
Camera shake: The picture trembles at hits and explosions.
Head bob: The view goes up and down with every step.
Motion blur: Everything smears when the camera turns.
Flashes: Bright light for a moment, as in explosions.
All of them: One switch turns off everything that moves the picture.
# 15.4
? Help that players can switch on when something is too hard for them.
Slower speed: The whole game runs a little slower.
More health: Mistakes hurt less.
Skipping a fight or puzzle: After a few tries, they may go on.
Aim help: The crosshair sticks to targets a little.
Hints: First a small one, then a clearer one.
None: Everybody plays the same game.
# 16.0
One, no multiplayer: Everything is easier to build and to test.
Two: Good for playing together on one sofa.
Three or four: A small group of friends.
Five to sixteen: Teams against each other. Needs a server and enough players.
More: A shared world. Far too much for a first game.
# 16.1
? Somebody's computer has to decide what is true, such as who opened the door first.
The host: The player who started the game. Cheap, but it ends when they leave.
A server: A computer that always runs. Fair, but it costs money every month.
Every player has their own: Everybody plays in their own world and only sees the others now and then.
Shared on one screen: All sit in front of the same computer. No network needed.
# 16.2
Everyone gets the same: No quarrel.
First come, first served: Exciting, but it causes arguments.
Each gets their own: Everybody finds different things, and nobody takes anything away.
They split them: The group decides who gets what.
# 16.3
The game pauses: The others wait. Fine among friends.
A computer takes over: It plays on for the missing player.
The player can return: Their place is kept for them.
The round ends: Simple, but a shame if it went on for long.
# 16.4
? "Griefing" is spoiling the game for others on purpose.
Only friends can join: The simplest protection.
Kick and block: The group throws out whoever misbehaves.
No harm to team mates: Your shots go through your friends.
Reports: Players tell you, and you have to look into it.
Not needed: For one player, or for friends on one sofa.
# 17.1
? The weakest computer on which the game still has to run well.
An old laptop: Simple pictures, but almost everybody can play.
A normal laptop: No graphics card of its own. Fine for 2D and simple 3D.
A Steam Deck: A small screen, so text must be big enough.
A gaming computer: Looks good, but fewer people can play.
A phone: Little memory, a touch screen and a battery that runs out.
# 17.2
? Frames are pictures per second. Resolution is how sharp each one is.
30 frames: Enough for calm games.
60 frames: Smooth. Right for most games with movement.
120 frames or more: For very fast games and special screens.
720p: Enough for a small screen such as the Steam Deck.
1080p: What most computer screens show.
4K: Very sharp, for big TVs. Needs a strong graphics card.
# 17.3
Automatic saving: The game saves by itself. Nobody forgets it.
Save points: Saving works only in certain places.
Several slots: Brothers and sisters each keep their own game.
Cloud saves: Carry on with the same game on another computer.
Old saves keep working: A new version of the game still opens old games.
No saves: A game that is over in one go does not need any.
# 17.4
Everything: The game never needs the internet.
Everything but multiplayer: Only playing together needs a connection.
Nothing: The game needs the internet all the time. Many players dislike that.
# 18.2
None: Everything still has to be made or found.
Concept art: Drawings that show how it should look one day.
2D pictures: Figures, backgrounds or icons that the game can use.
3D models: Figures and things that the engine can load.
Music or sounds: Finished pieces that you may use.
Code: Something already runs, perhaps from an earlier try.
# 18.3
Extra levels: Three good ones are better than ten half-finished ones.
Side quests: The main story works without them.
Extra characters: Every one needs art, animation and words.
Cutscenes: A few lines of text can tell the same.
Voices: They can still be added at the very end.
Extra modes: First the one that matters.
# 18.4
Paid tools: Only what is free.
Anything that is not open source: Only tools whose code is public.
AI-made art: Pictures are made by people.
AI-made voices: Voices are recorded with people.
Nothing: Use whatever works, as long as the licence allows it.
# 19.0
? A prototype is a rough first version to try out the idea.
People play again unasked: The best sign there is.
They finish it: They wanted to know how it goes on.
They laugh or shout: You see it on their faces.
They tell a friend: Or they ask when it comes out.
I enjoy it myself: A good start, but others should try it too.
# 19.1
? A problem so bad that the game must not come out with it.
Crashes: The game closes by itself.
Lost saves: Hours are gone. Players rarely forgive that.
Getting stuck: The player can neither go on nor back.
Slow parts: The picture stutters so much that it gets in the way.
Missing text: Empty boxes or words in the wrong language.
# 19.2
? Playtesters are people who try the game while you watch and say nothing.
Finish the tutorial without help: If you have to explain it, the tutorial is not done yet.
Reach the end: At least some of them should.
Say what the goal is: Ask after five minutes what they are trying to do.
Use the main action well: After a while it should look easy.
# 19.3
Frame rate: How many pictures per second, on the weakest computer.
Loading time: How long players look at a bar.
Memory use: Whether it still fits on a small computer.
Size of the download: Ten gigabytes put some people off.
# 19.4
? Who says that it is good enough to go out.
Me: You decide alone. Sleep on it first.
The team: Everybody agrees, or a majority does.
Playtesters: It goes out when they no longer get stuck.
Someone else: A client, a teacher or a publisher.`.trim().split("\n")) {
    if (line.startsWith("# ")) all[key = line.slice(2)] = {};
    else if (line.startsWith("? ")) questions[key] = line.slice(2);
    else { const at = line.indexOf(": "); all[key][line.slice(0, at)] = line.slice(at + 2); }
  }
  const marks = { "You decide": "Whoever builds the game chooses. The brief says so.", "Skip": "This question does not matter for your game. It is left out of the brief." };
  return { all, marks, about: (key, answer) => all[key]?.[answer] || marks[answer] || "", question: (key) => questions[key] || "" };
})();
