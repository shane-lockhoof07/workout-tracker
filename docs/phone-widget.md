# Logging drinks from an iPhone's home screen

A medium Shortcuts widget with four tiles:

| | |
|---|---|
| **Water 1 cup** | **Coffee** (asks 8, 12 or 16 oz) |
| **Single** | **Double** |

Each tap logs one drink, so three taps on Water are three cups. The app stores it,
works out the caffeine, and sends water on to Garmin Connect within about 15
minutes. Drinks logged while the app is out of reach wait in a file on the phone
and go with the next one, keeping their own times.

**Wait for the notification before tapping again.** Two runs at once share that
file, and one could delete it before the other's drink is sent.

## 1. A token for the phone

In the app: **Account > Devices**, name it "iPhone", **Add device**, and copy the
token (`wtd_...`). It is shown once. It can only log drinks for you; removing the
device stops it working. A shared copy of the shortcut contains the token, so
don't share it.

## 2. The shortcut that sends

In the **Shortcuts** app tap **+**, name it "Log a drink", and add these actions in
order:

1. **Format Date**: date **Current Date**, format **ISO 8601**, **Include ISO 8601
   Time** on.
2. **Text**: the Formatted Date, then ` | `, then the **Shortcut Input**.
3. **Append to Text File**: append the Text to `drinks.txt` in the Shortcuts
   folder, **Make New Line** on.
4. **Connect** (the Tailscale app's action), if you reach the app over Tailscale.
   Leave it out otherwise.
5. **Get File from Folder**: folder Shortcuts, path `drinks.txt`.
6. **Get Contents of URL**: `https://<your host>/workouts/_api/drinks`
   - Method **POST**
   - Headers: `Authorization` = `Bearer wtd_...` and
     `X-Requested-With` = `workout-tracker`
   - Request Body **File**, the file from step 5
7. **If** Contents of URL **contains** `Logged`: **Delete Files**, the file from step
   5, with **Confirm Before Deleting** off. **End If**.
8. **Show Notification**: Contents of URL.

Action names vary a little between iOS versions.

## 3. The four tiles

Make a folder named "Drinks" and leave "Log a drink" outside it. Add these
shortcuts to the folder, in this order. The texts must be exactly as written.

1. **Water 1 cup**: **Text** `Water 8 oz`, then **Run Shortcut** "Log a drink" with
   the Text as its input.
2. **Coffee**: **Choose from Menu** with a **Text** under each option, then after
   **End Menu**, **Run Shortcut** "Log a drink" with the **Menu Result** as its input.
   - 8 oz: `Drip coffee 1 cup`
   - 12 oz: `Drip coffee 1.5 cups`
   - 16 oz: `Drip coffee 2 cups`
3. **Single**: as Water, with `Espresso single`.
4. **Double**: as Water, with `Espresso double`.

Run each once in the Shortcuts app and allow what it asks for; that logs a real
drink.

For other sizes, any number of `oz` or `ml` works for water, and any half cup up to
10 for drip coffee.

## 4. The widget

Hold an empty part of the home screen, **Edit > Add Widget > Shortcuts**, and pick the
medium size. Then hold the widget, **Edit Widget**, and choose the "Drinks" folder.

## If something is wrong

| What it says | Why |
|---|---|
| Logged ... | Saved. |
| The app does not know this phone | The token is wrong, or the device was removed. |
| Missing X-Requested-With header | The second header in step 6 is missing. |
| drink must be like ... | A tile's text is not as in section 3, or **Shortcut Input** is missing in step 2. |
| time must be ISO 8601 ... | **Include ISO 8601 Time** is off in step 1. |
| An error from Shortcuts, or no answer | The app was out of reach. The drink is kept and goes with the next one. |

If drinks written wrongly keep being refused, delete `drinks.txt` from the
Shortcuts folder in the Files app.

## How much caffeine

A cup is 8 oz and counts as 95 mg, a shot of espresso as 63 mg (USDA averages).
Set your own on the Fluid intake page, under **Caffeine per drink**. Coffees
already logged keep what they were logged with.
