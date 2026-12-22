#include <string>
int helper(){return 1;}
class Service { public: int caller(){return helper();} };
