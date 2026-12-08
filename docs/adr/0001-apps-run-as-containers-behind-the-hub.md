# Apps run as containers behind the Hub

Each App is one or more containers that the Hub starts and stops, and the Hub is the only way in from the network: it signs Users in once, tells each App who the User is, terminates HTTPS, and generates and stores every App's secrets. We chose containers over in-process plugins or externally hosted apps because they let existing open source apps be adapted without rewrites, and a broken App cannot take the Hub down.
