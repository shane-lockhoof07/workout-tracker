# Logging drinks from an iPhone's home screen

An Apple Shortcut with one list: tap the widget, tap the drink. The app stores
it, works out the caffeine, and sends water on to Garmin Connect within about
15 minutes. Drinks logged while the app is out of reach wait in a file on the
phone and go with the next one, keeping their own times.

## 1. A token for the phone

In the app: **Account > Devices**, name it "iPhone", **Add device**, and copy the
token (`wtd_...`). It is shown once. It can only log drinks for you; removing the
device stops it working. A shared copy of the shortcut contains the token, so
don't share it.

## 2. The shortcut

In the **Shortcuts** app tap **+**, name it "Log a drink", and add these actions in
order:

1. **List**, one drink per item, in the order you want them:
   - `Drip coffee 1 cup`
   - `Drip coffee 0.5 cup`
   - `Drip coffee 1.5 cups`
   - `Drip coffee 2 cups`
   - `Espresso single`
   - `Espresso double`
   - `Water 8 oz`
   - `Water 16 oz`
   - `Water 24 oz`
2. **Choose from List**, from the List above.
3. **Format Date**: date **Current Date**, format **ISO 8601**, **Include ISO 8601
   Time** on.
4. **Text**: the Formatted Date, then ` | `, then the Chosen Item.
5. **Append to Text File**: append the Text to `drinks.txt` in the Shortcuts
   folder, **Make New Line** on.
6. **Connect** (the Tailscale app's action), if you reach the app over Tailscale.
   Leave it out otherwise.
7. **Get File from Folder**: folder Shortcuts, path `drinks.txt`.
8. **Get Contents of URL**: `https://<your host>/workouts/_api/drinks`
   - Method **POST**
   - Headers: `Authorization` = `Bearer wtd_...` and
     `X-Requested-With` = `workout-tracker`
   - Request Body **File**, the file from step 7
9. **If** Contents of URL **contains** `Logged`: **Delete Files**, the file from step
   7, with **Confirm Before Deleting** off. **End If**.
10. **Show Notification**: Contents of URL.

Action names vary a little between iOS versions.

Any number of `oz` or `ml` works for water, and any half cup up to 10 for drip
coffee. Run it once in the Shortcuts app and allow what it asks for.

## 3. The widget

Hold an empty part of the home screen, **Edit > Add Widget > Shortcuts**, pick the
small size, then hold the widget, **Edit Widget**, and choose "Log a drink".

## If something is wrong

| What it says | Why |
|---|---|
| Logged ... | Saved. |
| The app does not know this phone | The token is wrong, or the device was removed. |
| Missing X-Requested-With header | The second header in step 8 is missing. |
| time must be ISO 8601 ... | **Include ISO 8601 Time** is off in step 3. |
| An error from Shortcuts, or no answer | The app was out of reach. The drink is kept and goes with the next one. |

If drinks written wrongly keep being refused, delete `drinks.txt` from the
Shortcuts folder in the Files app.

## How much caffeine

A cup is 8 oz and counts as 95 mg, a shot of espresso as 63 mg (USDA averages).
Set your own on the Fluid intake page, under **Caffeine per drink**. Coffees
already logged keep what they were logged with.
